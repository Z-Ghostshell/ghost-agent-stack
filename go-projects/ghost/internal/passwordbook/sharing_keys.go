package passwordbook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/cloudflare/circl/hpke"
	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

type SharingKeyInfo struct {
	Version      int    `json:"version"`
	CryptoSuite  string `json:"crypto_suite"`
	KeyID        string `json:"key_id"`
	PublicKey    string `json:"public_key"`
	Fingerprint  string `json:"fingerprint"`
	TenantID     string `json:"tenant_id"`
	CollectionID string `json:"collection_id"`
	BookID       string `json:"book_id"`
	Ready        bool   `json:"ready"`
}
type sharingPrivateRecord struct {
	KeyID      string `json:"key_id"`
	PublicKey  string `json:"public_key"`
	PrivateKey string `json:"private_key"`
}
type sharingPrivateBody struct {
	Version     int    `json:"version"`
	PrincipalID string `json:"principal_id"`
	BookID      string `json:"book_id"`
	ActiveKeyID string `json:"active_key_id"`
	// Retired keys are retained in this encrypted document and migrated together.
	Keys []sharingPrivateRecord `json:"keys"`
}
type sharingKeyDocument struct {
	Version    int    `json:"version"`
	DEKID      string `json:"dek_id"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

func sharingPrivateAAD(tenant, collection, dekID string) []byte {
	b, _ := json.Marshal([]string{"ghost-password-sharing-private-v1", tenant, collection, vaultcrypto.SharingKeysPath, dekID})
	return b
}
func (s *Service) readSharingPrivate(ctx context.Context, deks map[string]DEK) (*sharingPrivateBody, error) {
	data, exists, err := s.Client.ReadRaw(ctx, vaultcrypto.SharingKeysPath)
	if err != nil {
		return nil, ErrSharingUnavailable
	}
	if !exists {
		return nil, nil
	}
	var doc sharingKeyDocument
	if json.Unmarshal(data, &doc) != nil || doc.Version != 1 {
		return nil, ErrSharingUnavailable
	}
	dek, ok := deks[doc.DEKID]
	if !ok {
		return nil, ErrUnknownDEK
	}
	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	nonce, err := sharingDecode(doc.Nonce, 12)
	if err != nil {
		return nil, err
	}
	ct, err := sharingDecode(doc.Ciphertext, 0)
	if err != nil {
		return nil, err
	}
	plain, err := vaultcrypto.OpenField(dek.Bytes(), ct, nonce, sharingPrivateAAD(k.TenantID, k.CollectionID, doc.DEKID))
	if err != nil {
		return nil, ErrSharingUnavailable
	}
	defer vaultcrypto.Zero(plain)
	var body sharingPrivateBody
	if json.Unmarshal(plain, &body) != nil || body.Version != 1 || body.BookID == "" || body.PrincipalID == "" || body.ActiveKeyID == "" || len(body.Keys) == 0 {
		return nil, ErrSharingUnavailable
	}
	seen := map[string]bool{}
	active := false
	for _, record := range body.Keys {
		private, err := sharingDecode(record.PrivateKey, 32)
		if err != nil {
			return nil, ErrSharingUnavailable
		}
		sk, err := hpke.KEM_X25519_HKDF_SHA256.Scheme().UnmarshalBinaryPrivateKey(private)
		vaultcrypto.Zero(private)
		if err != nil {
			return nil, ErrSharingUnavailable
		}
		pub, err := sk.Public().MarshalBinary()
		if err != nil || sharingEncode(pub) != record.PublicKey || seen[record.KeyID] || record.KeyID == "" {
			return nil, ErrSharingUnavailable
		}
		seen[record.KeyID] = true
		active = active || record.KeyID == body.ActiveKeyID
	}
	if !active {
		return nil, ErrSharingUnavailable
	}
	return &body, nil
}
func (s *Service) writeSharingPrivate(ctx context.Context, kr *Keyring, body *sharingPrivateBody) error {
	k, err := s.key(ctx)
	if err != nil {
		return err
	}
	dek, err := kr.Active()
	if err != nil {
		return err
	}
	plain, err := json.Marshal(body)
	if err != nil {
		return ErrSharingUnavailable
	}
	defer vaultcrypto.Zero(plain)
	ct, nonce, err := vaultcrypto.SealField(dek.Bytes(), plain, sharingPrivateAAD(k.TenantID, k.CollectionID, kr.ActiveDEKID))
	if err != nil {
		return ErrSharingUnavailable
	}
	doc := sharingKeyDocument{1, kr.ActiveDEKID, sharingEncode(nonce), sharingEncode(ct)}
	data, _ := json.Marshal(doc)
	info := s.sharingDescriptor(k, body)
	metadata, _ := json.Marshal(map[string]any{"password_sharing": info})
	p, err := s.Client.docPath(ctx, vaultcrypto.SharingKeysPath)
	if err != nil {
		return err
	}
	q := url.Values{"import_opaque_encrypted": {"true"}, "mime": {vaultcrypto.MIMESharingKeys}, "content_format": {vaultcrypto.ContentFormat}, "metadata": {string(metadata)}}
	if err := s.checkAttempt(ctx); err != nil {
		return err
	}
	_, _, err = s.Client.do(ctx, http.MethodPost, p+"?"+q.Encode(), data, "application/octet-stream")
	if err != nil {
		return ErrSharingUnavailable
	}
	return nil
}
func (s *Service) sharingDescriptor(k Key, body *sharingPrivateBody) SharingKeyInfo {
	info := SharingKeyInfo{Version: 1, CryptoSuite: SharingCryptoSuite, TenantID: k.TenantID, CollectionID: k.CollectionID, BookID: body.BookID}
	for _, record := range body.Keys {
		if record.KeyID == body.ActiveKeyID {
			info.KeyID, info.PublicKey = record.KeyID, record.PublicKey
			pub, _ := sharingDecode(record.PublicKey, 32)
			digest := sha256.Sum256(pub)
			info.Fingerprint = hex.EncodeToString(digest[:])
			info.Ready = true
		}
	}
	return info
}
func (s *Service) ensureSharingPrivate(ctx context.Context, kr *Keyring) error {
	identity, ok := IdentityFromContext(ctx)
	if !ok || identity.PrincipalID == "" {
		return nil
	} // legacy nonhuman callers cannot provision sharing
	body, err := s.readSharingPrivate(ctx, kr.DEKs)
	if err != nil {
		return err
	}
	if kr.BookID == "" {
		if body != nil {
			kr.BookID = body.BookID
		} else {
			kr.BookID = uuid.NewString()
		}
	}
	if body != nil {
		if body.PrincipalID != identity.PrincipalID || body.BookID != kr.BookID || (kr.SharingKeyID != "" && kr.SharingKeyID != body.ActiveKeyID) {
			return ErrSharingUnavailable
		}
		kr.SharingKeyID = body.ActiveKeyID
		return nil
	}
	if kr.SharingKeyID != "" {
		return ErrSharingUnavailable
	}
	pk, sk, err := hpke.KEM_X25519_HKDF_SHA256.Scheme().GenerateKeyPair()
	if err != nil {
		return ErrSharingUnavailable
	}
	private, err := sk.MarshalBinary()
	if err != nil {
		return ErrSharingUnavailable
	}
	defer vaultcrypto.Zero(private)
	pub, err := pk.MarshalBinary()
	if err != nil {
		return ErrSharingUnavailable
	}
	keyID := uuid.NewString()
	body = &sharingPrivateBody{Version: 1, PrincipalID: identity.PrincipalID, BookID: kr.BookID, ActiveKeyID: keyID, Keys: []sharingPrivateRecord{{keyID, sharingEncode(pub), sharingEncode(private)}}}
	if err := s.writeSharingPrivate(ctx, kr, body); err != nil {
		return err
	}
	kr.SharingKeyID = keyID
	return nil
}

// SharingKeyInfo never generates keys or extends the unlock session.
func (s *Service) SharingKeyInfo(ctx context.Context) (*SharingKeyInfo, error) {
	identity, ok := IdentityFromContext(ctx)
	if !ok || identity.PrincipalID == "" {
		return nil, ErrInvalidSharing
	}
	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	info := SharingKeyInfo{Version: 1, CryptoSuite: SharingCryptoSuite, TenantID: k.TenantID, CollectionID: k.CollectionID}
	md, exists, err := s.Client.ReadMetadata(ctx, vaultcrypto.SharingKeysPath)
	if err != nil {
		return nil, ErrSharingUnavailable
	}
	if !exists {
		return &info, nil
	}
	encoded, err := json.Marshal(md["password_sharing"])
	if err != nil || json.Unmarshal(encoded, &info) != nil || !info.Ready || info.Version != 1 || info.CryptoSuite != SharingCryptoSuite || info.TenantID != k.TenantID || info.CollectionID != k.CollectionID {
		return nil, ErrSharingUnavailable
	}
	// The descriptor is public; authenticated operations verify its private record.
	pub, err := sharingDecode(info.PublicKey, 32)
	if err != nil || info.KeyID == "" || info.BookID == "" {
		return nil, ErrSharingUnavailable
	}
	digest := sha256.Sum256(pub)
	if info.Fingerprint != hex.EncodeToString(digest[:]) {
		return nil, ErrSharingUnavailable
	}
	// Missing or replaced keyrings cannot leave a stale ready descriptor behind.
	keyringMetadata, initialized, err := s.Client.ReadMetadata(ctx, vaultcrypto.KeyringPath)
	if err != nil || !initialized {
		return nil, ErrSharingUnavailable
	}
	bookMetadata, _ := keyringMetadata["password_book"].(map[string]any)
	bookID, _ := bookMetadata["book_id"].(string)
	keyID, _ := bookMetadata["sharing_key_id"].(string)
	if bookID != info.BookID || keyID != info.KeyID {
		return nil, ErrSharingUnavailable
	}
	return &info, nil
}
