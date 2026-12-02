package passwordbook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func TestSharingPrepareSizeLimits(t *testing.T) {
	for _, mode := range []string{"fields", "bytes"} {
		t.Run(mode, func(t *testing.T) {
			svc, fv := newTestService(t)
			ctx := WithIdentity(context.Background(), Identity{PrincipalID: "owner", SessionID: "session"})
			if _, err := svc.Init(ctx, "owner-password-1!"); err != nil {
				t.Fatal(err)
			}
			fields := []FieldInput{{Key: "large", Value: strings.Repeat("x", MaxSharingFieldPlaintextBytes+1), Secret: true}}
			if mode == "fields" {
				fields = nil
				for i := 0; i < MaxSharingSecretFields+1; i++ {
					fields = append(fields, FieldInput{Key: fmt.Sprintf("field-%d", i), Value: "secret", Secret: true})
				}
			}
			sum, err := svc.Put(ctx, "entries/large", EntryInput{Kind: KindSecureNote, Name: "large", Fields: fields, FieldsSet: true})
			if err != nil {
				t.Fatal(err)
			}
			// The existing fakeVault reads request bodies once, which truncates
			// large writes; install the fully serialized stored entry explicitly.
			session, err := svc.session(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Release()
			dek, _ := session.Active()
			entry, err := BuildEntry(EntryInput{Kind: KindSecureNote, Name: "large", Fields: fields, FieldsSet: true}, dek, session.ActiveDEKID, sum.Path, time.Now(), "", nil)
			if err != nil {
				t.Fatal(err)
			}
			entry.ID = sum.EntryID
			raw, _ := json.Marshal(entry)
			fv.mu.Lock()
			doc := fv.docs[sum.Path]
			doc.body = raw
			fv.docs[sum.Path] = doc
			fv.mu.Unlock()
			sum.SourceVersion = EntryVersion(entry)
			info, _ := svc.SharingKeyInfo(ctx)
			source := SourceContext{"source", "owner", info.TenantID, info.CollectionID, info.BookID, sum.EntryID, sum.Path, "revision", sum.SourceVersion}
			result, err := svc.PrepareSharing(ctx, SharingPrepareRequest{1, SharingCryptoSuite, source, []SharingRecipient{{info.KeyID, info.PublicKey, "grant", "owner", "1"}}})
			if !errors.Is(err, ErrSharingSizeLimit) || result != nil {
				t.Fatalf("size limit %v %v", result, err)
			}
		})
	}
}

func TestSharingReceiptPinsOriginalDeadline(t *testing.T) {
	svc, _ := newTestService(t)
	at := time.Now().UTC()
	svc.now = func() time.Time { return at }
	svc.Sessions.now = svc.now
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "owner", SessionID: "session"})
	if _, err := svc.Init(ctx, "owner-password-1!"); err != nil {
		t.Fatal(err)
	}
	k, err := svc.key(ctx)
	if err != nil {
		t.Fatal(err)
	}
	receipt, ok := svc.Sessions.sharingReceipt(k, svc.Sessions.Generation(k))
	if !ok {
		t.Fatal("missing receipt")
	}
	at = at.Add(time.Minute)
	snapshot, ok := svc.Sessions.Get(k)
	if !ok {
		t.Fatal("session lost")
	}
	snapshot.Release()
	end, err := svc.ValidateSharingSession(ctx, receipt)
	if err != nil || !end.Equal(receipt.ExpiresAt) {
		t.Fatalf("receipt deadline enlarged %v %v", end, err)
	}
}
func TestSharingEmptyRevealValueSerialized(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "owner", SessionID: "session"})
	if _, err := svc.Init(ctx, "owner-password-1!"); err != nil {
		t.Fatal(err)
	}
	info, _ := svc.SharingKeyInfo(ctx)
	k, _ := svc.key(ctx)
	session, err := svc.session(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Release()
	body, err := svc.readSharingPrivate(ctx, session.DEKs)
	if err != nil {
		t.Fatal(err)
	}
	source := SourceContext{"source", "owner", k.TenantID, k.CollectionID, info.BookID, "entry", "entries/empty", "revision", "digest"}
	revisionKey, err := vaultcrypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	defer vaultcrypto.Zero(revisionKey)
	sealed, err := sealSharingField(revisionKey, source, "empty", nil)
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := wrapSharingKey(revisionKey, source, SharingRecipient{body.ActiveKeyID, info.PublicKey, "grant", "owner", "1"})
	if err != nil {
		t.Fatal(err)
	}
	output, err := svc.DecryptSharing(ctx, SharingDecryptRequest{Version: 1, CryptoSuite: SharingCryptoSuite, Source: source, Envelope: envelope, Field: "empty", Operation: "reveal", SealedField: sealed})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(output)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if json.Unmarshal(raw, &wire) != nil {
		t.Fatal("invalid JSON")
	}
	if value, exists := wire["value"]; !exists || value != "" {
		t.Fatalf("empty value omitted: %s", raw)
	}
}

func TestSharingCustomCJKField(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "owner", SessionID: "session"})
	if _, err := svc.Init(ctx, "owner-password-1!"); err != nil {
		t.Fatal(err)
	}
	field := strings.Repeat("界", 64)
	sum, err := svc.Put(ctx, "entries/cjk", EntryInput{Kind: KindSecureNote, Name: "note", Fields: []FieldInput{{Key: field, Value: "value", Secret: true}}, FieldsSet: true})
	if err != nil {
		t.Fatal(err)
	}
	info, _ := svc.SharingKeyInfo(ctx)
	source := SourceContext{"source", "owner", info.TenantID, info.CollectionID, info.BookID, sum.EntryID, sum.Path, "revision", sum.SourceVersion}
	prepared, err := svc.PrepareSharing(ctx, SharingPrepareRequest{1, SharingCryptoSuite, source, []SharingRecipient{{info.KeyID, info.PublicKey, "grant", "owner", "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	revealed, err := svc.DecryptSharing(ctx, SharingDecryptRequest{Version: 1, CryptoSuite: SharingCryptoSuite, Source: prepared.Source, Envelope: prepared.Envelopes[0], Field: field, Operation: "reveal", SealedField: prepared.Fields[field]})
	if err != nil || revealed.Value != "value" {
		t.Fatalf("CJK reveal %v %v", revealed, err)
	}
}
func TestSharingLegacyUnlockPreservesRecoveryCodeFormat(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "owner", SessionID: "session"})
	kr, err := NewKeyring(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer kr.Zero()
	kr.BookID = ""
	for path, secret := range map[string]string{vaultcrypto.KeyringPath: "owner-password-1!", vaultcrypto.RecoveryPath: "LEGACY123456!"} {
		sealed, err := kr.Seal(secret)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Client.WriteEncrypted(ctx, path, sealed.Ciphertext, sealed.Envelope, map[string]any{"password_book": map[string]any{"v": 1, "recovery_format": "code"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Unlock(ctx, "owner-password-1!", ""); err != nil {
		t.Fatal(err)
	}
	status, err := svc.Status(ctx)
	if err != nil || status.RecoveryFormat != RecoveryFormatCode {
		t.Fatalf("legacy status %v %v", status, err)
	}
}
