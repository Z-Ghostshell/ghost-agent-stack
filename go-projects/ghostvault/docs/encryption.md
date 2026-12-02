# Encrypted notes

GhostVault supports **server-side, per-note password encryption**. Encrypted notes are stored as ciphertext in the blob store; the vault never indexes them for search.

## Threat model

| Property | Behavior |
|----------|----------|
| At rest | Blob bytes are AES-256-GCM ciphertext |
| Password storage | Never persisted; only KDF salt + nonce in version metadata |
| Search | Encrypted versions are excluded from all search modes |
| Transit | Password sent in `X-Vault-Encryption-Password` header over TLS |
| Server visibility | Plaintext exists briefly in memory during encrypt/decrypt requests |
| Recovery | No password recovery; lost password means lost content |

## API

### Encrypt on write

```
POST /v1/tenants/{t}/collections/{c}/paths/{path}?encrypt=true&wait=true
Header: X-Vault-Encryption-Password: <note-password>
Body: plaintext bytes
```

Minimum password length: 6 characters.

### Read decrypted text

```
GET .../paths/{path}?content=text
Header: X-Vault-Encryption-Password: <note-password>
```

### Read metadata (no password)

```
GET .../paths/{path}?content=metadata
```

Response includes `version.IsEncrypted: true`.

### Read raw ciphertext (no password)

```
GET .../paths/{path}?content=raw
```

Returns `application/octet-stream` for encrypted versions.

## Crypto

- **KDF:** Argon2id (64 MiB, 3 iterations, parallelism 4)
- **Cipher:** AES-256-GCM
- **Envelope:** stored in `document_versions.metadata.encryption`

## Agent proposals

Create/update draft ops targeting an encrypted document path are rejected with `409 encrypted_document`.

## Client integration

The primary UI is **ghost-agent-app**: right-click Encrypt in the vault explorer, password unlock in the note viewer. See the ghost-agent-app feature docs for UX details.
