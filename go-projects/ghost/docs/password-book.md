# Password book

A vault collection (`Password`) for storing credentials. Account metadata stays
searchable; secret fields are encrypted at rest. **Ghost and the authenticated
gateway receive the passphrase and process plaintext; GhostVault stores ciphertext.**
This is not a zero-knowledge vault. A compromised running Ghost process, gateway,
client device, or approved destination is outside the no-model-secret boundary.

Supported entry kinds (discriminated by `kind`):

| Kind | Plaintext (searchable) | Sealed |
|---|---|---|
| `password` (default) | name, account, url, notes, tags | password (`secret`), totp |
| `card` | name, cardholder, brand, exp, last4, notes, tags | number, cvv, pin |
| `ssh_key` | name, key_type, fingerprint, public_key, notes, tags | private_key, passphrase |
| `secure_note` | name, notes, tags, non-secret custom fields | custom fields marked secret |
| `api_key` | name, required platform, optional account_identifier/workspace_identifier, notes, tags | api_key |
| `identity` | required name, notes, tags, non-secret custom fields | optional personal_id, social_security_number, custom fields marked secret |

Existing password entries keep their top-level `secret` / `totp` slots. Newer
kinds store sealed values in a `secrets` map keyed by field name. On update,
omitting a secret field keeps the prior sealed value so metadata edits do not
require retyping a private key, card number, or API key. An `api_key` entry stores
exactly one key in the reserved encrypted `secrets.api_key` slot. `platform` is
trimmed and required; the two identifiers are trimmed and optional. API key
reveals use the field-scoped v2 API and return only `{path, field, value}`.

An `identity` entry requires only `name`. `personal_id` (Personal ID) and
`social_security_number` (Social Security / National ID) are optional dedicated
values stored only in their reserved encrypted `secrets` slots. Additional
identity numbers use custom fields, which default to secret in the desktop
Identity editor. Blank dedicated values on update preserve the existing
ciphertext. The UI requests each revealed field separately; it never prefetches
the complete `secrets` map.
Existing secure notes are not migrated automatically, and identity attachments
and sharing are outside this change.

## Entry sharing

Authenticated, view-only sharing of individual entries is implemented for cloud
accounts; production rollout is not yet approved. Public password-book sharing
remains prohibited.

## Bundles

A bundle is a named group of entries of any kind, with a free-text memo.
Each bundle is a plaintext document at `bundles/<slug>-<8hex>` (MIME
`application/vnd.ghost.password-bundle+json`) holding `{v, id, name, memo,
entries}`, where `entries` are entry paths. A document written when a bundle
was locked to one kind may still contain `kind`; it is ignored, and the next
save omits it. Every save checks that each member exists, or the save is
rejected. A bundle holds at most 100 entries, a name of at most 200 characters,
and a memo of at most 16 KiB. Bundles contain no secrets, so `GET v2/bundles`
works while the book is locked and the extractor indexes only the name and
memo. `POST v2/bundle` (create, or update when `path` is given; omit `entries`
to keep the members) and `POST v2/bundle/delete` are sensitive writes and need
an unlocked book. Deleting an entry removes it from every bundle. Deleting a
bundle never deletes its entries. The capabilities response includes
`mixed_bundles: 1` so a client can tell this engine accepts mixed members.

Sharing a bundle shares every member entry.

## Storage layout

All book documents live in one collection. Paths are defined once in
`go-libs/vaultcrypto/passwordbook.go` and mirrored in Python and TypeScript.

| Path | Contents |
|---|---|
| `.keyring` | Data keys, wrapped under the user's **passphrase** |
| `.keyring.recovery` | The same data keys, wrapped under the user's **recovery phrase** |
| `.sharing-keys` | Own-book-DEK sealed sharing private keys, excluded from indexing |
| `entries/<slug>` | One credential |
| `bundles/<slug>` | A named group of entry paths, any kinds (plaintext metadata) |

Both keyrings are stored `is_encrypted`, which excludes them from every search
mode and skips indexing entirely. Entries are **not** — their secret fields are
already ciphertext, and leaving the document itself unencrypted is what keeps
`name` / `account` / `url` searchable. A vault-side extractor
(`ghostvault/internal/extract/password.go`) indexes only those non-secret fields,
using an allow-list struct so a field added later cannot silently start being
indexed. For `api_key`, the positive allow-list adds only `platform`,
`account_identifier`, and `workspace_identifier`; it never reads `api_key`,
`secrets`, cipher metadata, DEK ids, or unknown future fields. Identity adds no
plaintext identifier to the allow-list: only its shared `name`, `notes`, `tags`,
and non-secret custom fields are indexed. `personal_id`,
`social_security_number`, the `secrets` map, cipher metadata, and DEK ids are
never indexed.

Entry paths carry **no file extension**: vault format resolution consults the
extension before the MIME type, so a leaf like `gmail.com` would be misread.

## Key hierarchy

```
passphrase ──Argon2id(256 MiB)──┐
                                ├──> AES-GCM wrap ──> data key (DEK) ──> each entry's secret
recovery phrase ──Argon2id──────┘
```

A random 32-byte DEK encrypts each secret. The DEK is wrapped twice — once per
secret. Changing the passphrase is O(1) in entry count: the DEK is
re-wrapped and entries are untouched. The two keyring writes are **not atomic**.

Sealed fields bind `dek_id || path || field` as AES-GCM additional data, so a
ciphertext cannot be relocated between entries or slid from the TOTP slot into
the password slot.

Completed operations aim to keep both wraps consistent. The vault has no
cross-document transaction, so `Service.writeKeyring` cannot guarantee that
invariant after a crash or a failed second write. Keep a recoverable encrypted
backup before manually rotating keys; do not infer that an interrupted response
means no write occurred. See the recovery limitation below.

## The recovery phrase

24 BIP-39 words (256 bits). BIP-39 rather than a random string because the last
word encodes a checksum: a mistyped or transposed word is caught locally, before
any decryption is attempted, so the user is told "check your words" instead of an
ambiguous "wrong secret" at the worst possible moment.

Shown exactly once, at setup and after any operation that reissues it. It is
stored only as a key wrap, so it cannot be re-read — a stolen unlocked session
cannot exfiltrate it.

Normalization is **lowercase + collapse whitespace**. An uppercase phrase fails
BIP-39 validation outright, so this is required for correctness, not politeness.
Books created before the phrase hold a dash-grouped code normalized the opposite
way (uppercase, dashes stripped); `normalizeRecoverySecret` detects which by
looking for whitespace. `Status.recovery_format` reports `bip39` or `code` from
public metadata, without unlocking, so the UI can offer an upgrade.

## The four operations that touch keys

| Operation | Needs | Entries rewritten | Reissues phrase |
|---|---|---|---|
| `RotatePassphrase` | current passphrase | no | yes |
| `ResetPassphrase` | recovery phrase | no | yes |
| `RotateDEK` | current passphrase | **yes, all** | yes |
| admin `delete_book` | nothing | destroyed | n/a |

**`ResetPassphrase` is the one the phrase exists for.** Unlocking with the phrase
alone is not enough: it opens the book but leaves the user with no passphrase
they know, so every future session would need the phrase again — turning a
one-time offline backup into a daily credential.

**`RotateDEK` reissues the phrase because it must.** It mints a new DEK,
re-encrypts every entry, then prunes the old key. A recovery wrap still naming
the pruned key would open the book and fail every read. Since the phrase cannot
be re-derived to re-seal, rotation issues a new one — and the UI must display it.
This was a real bug (see `TestService_RotateDEK_recoveryPhraseStillWorks`).

Rotation is **not atomic**. The passphrase keyring retains old and new keys while
entries migrate; recovery's old wrap does not acquire the new key until finalization.
**Known pre-existing limitation:** after a partially successful, interrupted DEK
rotation, the current master passphrase can read every entry, but the old recovery
phrase alone cannot read migrated entries. Keep that passphrase until rotation
completes and the replacement recovery is saved. The existing all-writes-fail
regression does not cover partial success.

Recovery-first reset/change writes have a related interruption window: recovery
may have changed before the passphrase write or response succeeds. No automatic
rotation or storage migration is performed by the security release. A crash-safe,
acknowledged recovery protocol is a separate follow-up; this limitation prevents
claiming an unconditional recovery/rollback guarantee.

## What an admin can and cannot do

The administration API can create an empty collection and destructively delete a
book. Storage ciphertext alone does not provide an admin with its decryption key.
However, Ghost receives passphrases and holds unlocked keys: an operator with
process/code access can read them. Do not describe that as cryptographic isolation
from the running server.

Sensitive password HTTP routes require both engine admin authentication **and** an
independent, request-bound Ed25519 human assertion. An admin/service credential
alone cannot unlock, reveal, write, rotate, or approve through these routes. This
is an authorization boundary, not a defense against a compromised trusted process.
Recovery can reset a forgotten passphrase, subject to the interruption limitation
above.

## Unlock sessions

The unwrapped DEK lives in the Ghost runtime (`internal/passwordbook.Sessions`),
keyed on `(agent, tenant, collection, principal, human session)`. Tenant/book and
session changes cannot inherit another unlock.

15-minute **idle** TTL and a **30-minute absolute** lifetime: key use slides idle
expiry but cannot extend the absolute deadline. Status/approval polling does not
slide expiry. Key snapshots own copies and are wiped on release; generation checks
reject late unlocks, stale reveals and new uses after lock. Physical-book writes
and rotations serialize across human sessions. Already-dispatched remote writes
or credential submissions cannot be recalled by locking.

Explicit lock, agent stop/delete and vault metadata changes revoke agent unlocks
and pending broker requests. Rotation/reset invalidate sessions across the physical
book; HTTP mutation handlers revoke broker requests before and after mutation,
including unclaimed requests from another agent sharing that tenant/collection.
This is not a prohibition on new requests during rotation, and final cleanup cannot
recall an operation already dispatched. Gateway logout durably revokes the
authentication session and attempts an engine lock; no new human assertions can be
minted for that session. Restart loses all in-memory unlocks and approvals; no
automatic replay occurs.

New master passphrases chosen at setup/reset/change require at least 12 Unicode
codepoints plus the existing digit and punctuation/symbol requirements. This rule
does not run when unlocking or authenticating with the current passphrase. Existing
crypto rewrap requirements remain unchanged; no automatic passphrase upgrade occurs.

Legacy `syscall.password.reveal`, `put`, and `delete` return only
`secure_action_required`; supplied plaintext is neither executed nor echoed.
To show a credential in chat, `syscall.password.get` returns non-secret
metadata plus `references[].markdown`. The app renders that Markdown as a
password wrap; plaintext is revealed only in the trusted UI after unlock.
The secret never enters the model context. Metadata discovery remains available. `syscall.password.request` creates a
non-secret request and `request_status` returns status only. Tool references are
not approval credentials. Diagnostic representations omit password payloads before
fan-out, and sensitive provider runs suppress content capture. This does not
retroactively clean historical logs or prevent a user from independently pasting
secrets into ordinary chat.

## Versioned human API and credential broker

Every sensitive call uses `/api/agents/{id}/password/v2/`. Existing status,
entries and lock routes remain compatible. Other legacy paths return structured
`426 secure_upgrade_required`; whole-entry reveal is intentionally unavailable.
New clients check `v2/capabilities` and still send execution to versioned paths,
so a different old worker returns 404 rather than executing an insecure fallback.
All password responses, including errors and recovery output, use `no-store`.

- `POST v2/reveal {path,field}` returns one field directly to the trusted UI.
- `POST v2/totp {path}` computes a code without disclosing the seed to the model.
- `POST v2/generate {length}` generates 16–128 characters (default 24).
- Manual init/unlock/entry/delete/reset/rotation have matching v2 aliases.
- `GET v2/requests` claims pending requests for the authenticated unlocked session.
- `POST v2/approve {request_id}` consumes and executes once; `v2/cancel` cancels.

Requests expire after 60 seconds and bind agent/tenant/book, ciphertext entry
version, field, operation and destination. The first authenticated unlocked UI to
list an unclaimed request binds its principal/session/generation; another session
cannot approve it. Approval bodies do not accept destination or secret overrides.
Consumption happens before decrypt/use, including on ambiguous network failures.

HTTP operations deliberately support only an exact HTTPS URL on port 443, one
method, no body, and `Authorization` (raw/bearer) or `X-API-Key` (raw). No redirects,
environment proxies, private/metadata/reserved destinations, arbitrary headers,
response bodies or response headers. DNS targets are checked then dialed by
validated IP, while TLS verifies the original hostname. Existing named connections
are unchanged and do not inherit these guarantees.

Browser fill uses a separate privileged bridge channel with negotiated safe
observations and credential-fill capability. It binds connection/tab/top-frame/
document/element/HTTPS origin/same-origin form action and returns status only.
Unsupported extensions fail closed. Credential-bearing tabs require human takeover;
ordinary automation does not regain readback after navigation or reconnect.
Screenshots are unavailable where pixel masking cannot be guaranteed. Destination
scripts can read a password deliberately filled into their DOM; approving a site
does not make a malicious site safe.

Desktop/mobile fields reveal only on explicit action and clear on hide, timeout,
lock, navigation and background. Late async results are ignored. JavaScript drops
references but cannot guarantee memory zeroization. OS/browser clipboard clearing
has platform-specific limits.


## Non-authorizing password references

`syscall.password.get` returns its existing flat metadata plus
`references: [{field, label, reference, markdown}]`. Each `reference` is a canonical
URI; `markdown` is a server-generated, escaped link ready to copy into chat. Labels
are display metadata, never authorization. Issuance works while locked and uses a
single encrypted snapshot for metadata, field selection and version. TOTP, unset
slots and empty encrypted values are excluded; neither plaintext nor ciphertext
is returned to the model. Legacy plaintext tools remain disabled.

The URI contract is:

```text
ghost://password/v1/<agent>/<book>/<version>/<field>/<path>
```

Each variable is one UTF-8 RFC3986 component: only `A-Z a-z 0-9 -._~` remain
literal, all other bytes use uppercase `%HH` escapes (including path slashes as
`%2F`). Parsing requires exact canonical reserialization. Agent and field are
nonempty and at most 128 UTF-8 bytes; `totp` is not a reference field. The relative
path is at most 2048 bytes, with no empty, `.` or `..` segments. Agent, field and
path reject backslashes and C0/C1 controls. The URI is at most 8192 bytes. Book and
version are lowercase 64-character SHA-256 hex digests. Book hashes
`"ghost-password-reference-v1\0" || JSON([tenantID, collectionID])`, not the tenant
name alone. Version hashes the parsed encrypted entry, including metadata; it is
not a password hash. The internal parsed representation is
`{version:1, agent_id, book, entry_version, field, path}`.

Clients negotiate the additive `reference_reveal` capability and use only
`POST /api/agents/{id}/password/v2/reveal-reference` with
`{"reference":"<canonical URI>"}`. Success returns exactly
`{reference, path, field, value}`, preserving the original URI. The body rejects
unknown/duplicate properties and trailing JSON; all responses are `no-store`.
The route requires both admin authentication and the independent body-bound human
assertion, and the service also requires a live unlock for that principal/session.
Possessing a reference cannot unlock a book or borrow another human's session.

Reveal pins the authenticated agent's current physical book, checks the reference
fingerprint, and compares the entry version against the exact snapshot decrypted.
It never re-resolves a collection name between validation and read. Edits,
normal delete/recreate operations, tenant/collection rebinding and stale unlock
generations fail closed; there is no unversioned fallback. As with existing broker
versions, exact replay of identical stored ciphertext/metadata is not distinguishable
from the original snapshot. References are not an anti-rollback storage mechanism.
TOTP and clipboard operations are not part of this reference API.

Desktop and mobile render these links as password wraps only in completed
assistant chat replies. Documents, user messages, streaming fragments and code
examples cannot activate them. History retains the URI, not the revealed value.
Reopening a conversation starts masked and makes no reveal request. A locked wrap
opens the trusted unlock dialog without sending a chat turn; unlocking still
requires a separate Reveal click.

Revealed values live only in the authenticated response and short-lived leaf UI
state, displayed through a read-only textarea's live value rather than DOM text
or serialized attributes. Hide, the 20-second limit, lock, logout, backgrounding,
navigation and unmount discard the value and invalidate delayed responses. Each
reveal owns an abort signal: cancellation during capability negotiation prevents
the subsequent reveal request, even if the transport ignores abort. It cannot
recall a request already handed to native transport (Electron IPC does not forward
the renderer's signal). A current locked-server response immediately offers Unlock
without fetching again. Explicit reference Unlock never becomes book setup.
Wraps have no Copy action. Application selection/read-aloud excludes sensitive UI;
source-message speech uses a neutral protected-password label. Screenshot-note
capture clears values and blocks new reveals while capture is pending.

These controls do not prevent OS screenshots, photography, manual retyping,
accessibility/device inspection of a deliberately revealed field, a compromised
trusted renderer/server, or recovery from JavaScript heap memory. They do not
establish that historical credentials were never disclosed.

## The book is not reachable through `syscall.vault.*`

Leaving entries unencrypted keeps `name` / `account` / `url` searchable, which is
the point — but it also puts them one plain `vault.search` away from any agent
holding the generic vault tools, with the unlock gate nowhere in the path. The
crypto still holds (the extractor allow-list means no ciphertext is ever
indexed), so this leaks no secret. What it leaks is worse than nothing: an agent
reading an entry sees the *account* next to a document *named* for a password,
and one plausible inference later reports the account as the credential. This
happened — a Ghostline agent answered "the test password is <the account's email address>" from a
`vault.read` of an entry it should never have reached.

So `internal/tools/vault_restricted.go` refuses the collection in every
collection-scoped vault tool, and omits it from `vault.discover`. Three things
that guard has to get right, each of which was a live hole:

- **UUIDs, not just names.** `resolveCollection` short-circuits on any
  UUID-shaped ref without asking the server, and `discover` hands out the id of
  every collection. The guard resolves ids back to names before deciding.
- **Empty means everything.** GhostVault reads an absent or empty `collections`
  field as *search the whole tenant* (`api/search.go` `resolveCollections`
  returns a nil filter). Stripping restricted names from a search request
  without replacing them would widen it to include them. `vault.search` now
  always sends a positively-scoped list, and fails rather than send an empty one.
- **Fail closed.** If the collections lookup errors, the guard refuses — an
  unverifiable ref cannot be shown to not be the book.

This is client-side only. A forged API key hitting gvsvd directly still reads the
book; server-side, only share creation refuses it (`api/shares.go`
`isPasswordBookCollection`, which detects by content so a renamed book is still
caught). The same guard withholds the runtime's `__`-prefixed collections —
notably `__user_dialog`, where an agent searching its own prior turns can
retrieve its own earlier answer and read it back as corroboration.
