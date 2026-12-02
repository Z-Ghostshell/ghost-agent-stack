package passwordbook

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cloudflare/circl/hpke"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func sharingTestRecipient(t *testing.T, id string) (SharingRecipient, []byte) {
	t.Helper()
	pk, sk, err := hpke.KEM_X25519_HKDF_SHA256.Scheme().GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := pk.MarshalBinary()
	private, _ := sk.MarshalBinary()
	return SharingRecipient{KeyID: "key-" + id, PublicKey: sharingEncode(pub), GrantID: "grant-" + id, RecipientID: id, AuthorizationVersion: "1"}, private
}
func TestSharingCryptoRecipientsAndContext(t *testing.T) {
	source := SourceContext{"source", "owner", "tenant", "collection", "book", "entry", "entries/test", "revision", "digest"}
	key, err := vaultcrypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	defer vaultcrypto.Zero(key)
	sealed, err := sealSharingField(key, source, "secret", []byte("one field"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alice", "bob"} {
		recipient, private := sharingTestRecipient(t, id)
		defer vaultcrypto.Zero(private)
		envelope, err := wrapSharingKey(key, source, recipient)
		if err != nil {
			t.Fatal(err)
		}
		unwrapped, err := unwrapSharingKey(private, source, envelope)
		if err != nil {
			t.Fatal(err)
		}
		defer vaultcrypto.Zero(unwrapped)
		plain, err := openSharingField(unwrapped, source, "secret", sealed)
		if err != nil || string(plain) != "one field" {
			t.Fatalf("roundtrip %q %v", plain, err)
		}
		vaultcrypto.Zero(plain)
		changed := source
		changed.RevisionID = "other"
		if _, err := unwrapSharingKey(private, changed, envelope); err == nil {
			t.Fatal("wrong source accepted")
		}
		envelope.RecipientID = "other"
		if _, err := unwrapSharingKey(private, source, envelope); err == nil {
			t.Fatal("wrong recipient accepted")
		}
		if _, err := openSharingField(unwrapped, source, "other", sealed); err == nil {
			t.Fatal("wrong field accepted")
		}
		_, wrong := sharingTestRecipient(t, "wrong")
		defer vaultcrypto.Zero(wrong)
		if _, err := unwrapSharingKey(wrong, source, envelope); err == nil {
			t.Fatal("wrong key accepted")
		}
	}
}
func TestSharingServiceRestartAndSession(t *testing.T) {
	owner, _ := newTestService(t)
	recipient, fv := newTestService(t)
	ownerCtx := WithIdentity(context.Background(), Identity{PrincipalID: "owner", SessionID: "owner-session"})
	recipientCtx := WithIdentity(context.Background(), Identity{PrincipalID: "recipient", SessionID: "recipient-session"})
	if _, err := owner.Init(ownerCtx, "owner-password-1!"); err != nil {
		t.Fatal(err)
	}
	init, err := recipient.Init(recipientCtx, "recipient-password-1!")
	if err != nil {
		t.Fatal(err)
	}
	summary, err := owner.Put(ownerCtx, "entries/test", EntryInput{Account: "account", Secret: "shared-secret", TOTP: "JBSWY3DPEHPK3PXP"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := recipient.SharingKeyInfo(recipientCtx)
	if err != nil || !info.Ready {
		t.Fatalf("info %v %v", info, err)
	}
	ownerInfo, _ := owner.SharingKeyInfo(ownerCtx)
	source := SourceContext{"source", "owner", ownerInfo.TenantID, ownerInfo.CollectionID, ownerInfo.BookID, summary.EntryID, summary.Path, "revision", summary.SourceVersion}
	prepared, err := owner.PrepareSharing(ownerCtx, SharingPrepareRequest{1, SharingCryptoSuite, source, []SharingRecipient{{info.KeyID, info.PublicKey, "grant", "recipient", "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	req := SharingDecryptRequest{Version: 1, CryptoSuite: SharingCryptoSuite, Source: prepared.Source, Envelope: prepared.Envelopes[0], Field: FieldSecret, Operation: "reveal", SealedField: prepared.Fields[FieldSecret]}
	revealed, err := recipient.DecryptSharing(recipientCtx, req)
	if err != nil || revealed.Value != "shared-secret" {
		t.Fatalf("reveal %v %v", revealed, err)
	}
	if _, err := recipient.ValidateSharingSession(recipientCtx, revealed.Session); err != nil {
		t.Fatal(err)
	}
	wrongCtx := WithIdentity(context.Background(), Identity{PrincipalID: "other", SessionID: "recipient-session"})
	if _, err := recipient.ValidateSharingSession(wrongCtx, revealed.Session); !errors.Is(err, ErrLocked) {
		t.Fatalf("foreign receipt %v", err)
	}
	req.Field, req.SealedField = FieldTOTP, prepared.Fields[FieldTOTP]
	if _, err := recipient.DecryptSharing(recipientCtx, req); !errors.Is(err, ErrInvalidSharing) {
		t.Fatalf("seed reveal %v", err)
	}
	req.Operation = "totp"
	if result, err := recipient.DecryptSharing(recipientCtx, req); err != nil || len(result.Code) != 6 || result.Value != "" {
		t.Fatalf("totp %v %v", result, err)
	}
	past := time.Now().Add(-time.Second)
	req.ExpiresAt = &past
	if _, err := recipient.DecryptSharing(recipientCtx, req); err == nil {
		t.Fatal("expiry accepted")
	}
	if _, err := recipient.Lock(recipientCtx); err != nil {
		t.Fatal(err)
	}
	lockedInfo, err := recipient.SharingKeyInfo(recipientCtx)
	if err != nil || *lockedInfo != *info {
		t.Fatalf("locked descriptor %v %v", lockedInfo, err)
	}
	if _, err := recipient.Unlock(recipientCtx, "recipient-password-1!", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := recipient.ValidateSharingSession(recipientCtx, revealed.Session); !errors.Is(err, ErrLocked) {
		t.Fatal("old generation valid")
	}
	restarted := NewService(recipient.Client, New(DefaultTTL), recipient.AgentID)
	if _, err := restarted.Unlock(recipientCtx, "", init.RecoveryPhrase); err != nil {
		t.Fatal(err)
	}
	restartInfo, err := restarted.SharingKeyInfo(recipientCtx)
	if err != nil || *restartInfo != *info {
		t.Fatalf("restart key %v %v", restartInfo, err)
	}
	if _, err := restarted.ValidateSharingSession(recipientCtx, revealed.Session); !errors.Is(err, ErrLocked) {
		t.Fatal("old runtime valid")
	}
	req.Field, req.Operation, req.SealedField, req.ExpiresAt = FieldSecret, "reveal", prepared.Fields[FieldSecret], nil
	if result, err := restarted.DecryptSharing(recipientCtx, req); err != nil || result.Value != "shared-secret" {
		t.Fatalf("restart reveal %v %v", result, err)
	}
	rotation, err := restarted.RotateDEK(recipientCtx, "recipient-password-1!")
	if err != nil || !rotation.Complete {
		t.Fatalf("rotate %v %v", rotation, err)
	}
	if result, err := restarted.DecryptSharing(recipientCtx, req); err != nil || result.Value != "shared-secret" {
		t.Fatalf("rotated reveal %v %v", result, err)
	}
	entries, err := restarted.List(recipientCtx)
	if err != nil || len(entries) != 0 {
		t.Fatal("private record listed")
	}
	doc, _ := fv.doc(vaultcrypto.SharingKeysPath)
	if strings.Contains(string(doc.body), "private_key") || strings.Contains(string(doc.body), "shared-secret") {
		t.Fatal("private plaintext stored")
	}
}
func TestEntryIdentityResealAndLegacyPrepare(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "owner", SessionID: "session"})
	if _, err := svc.Init(ctx, "owner-password-1!"); err != nil {
		t.Fatal(err)
	}
	first, err := svc.Put(ctx, "entries/test", EntryInput{Account: "test", Secret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := svc.Put(ctx, first.Path, EntryInput{Account: "test", Name: "edit"})
	if err != nil || updated.EntryID != first.EntryID {
		t.Fatalf("update id %v %v", updated, err)
	}
	if _, err := svc.RotateDEK(ctx, "owner-password-1!"); err != nil {
		t.Fatal(err)
	}
	rotated, err := svc.Get(ctx, first.Path)
	if err != nil || rotated.EntryID != first.EntryID {
		t.Fatalf("rotation id %v %v", rotated, err)
	}
	doc, _ := fv.doc(first.Path)
	entry, err := ParseEntry(doc.body)
	if err != nil {
		t.Fatal(err)
	}
	entry.ID = ""
	if err := svc.Client.WriteEntry(ctx, first.Path, entry); err != nil {
		t.Fatal(err)
	}
	info, _ := svc.SharingKeyInfo(ctx)
	recipient, private := sharingTestRecipient(t, "recipient")
	defer vaultcrypto.Zero(private)
	source := SourceContext{"source", "owner", info.TenantID, info.CollectionID, info.BookID, "", first.Path, "revision", EntryVersion(entry)}
	result, err := svc.PrepareSharing(ctx, SharingPrepareRequest{1, SharingCryptoSuite, source, []SharingRecipient{recipient}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Source.EntryID == "" || result.Source.SourceVersion == source.SourceVersion {
		t.Fatal("legacy identity not persisted")
	}
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), `"value"`) || strings.Contains(string(raw), `"private_key"`) {
		t.Fatal("prepare plaintext")
	}
}
