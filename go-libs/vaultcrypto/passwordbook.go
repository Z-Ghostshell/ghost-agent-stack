package vaultcrypto

import "strings"

// The password book's storage layout. These constants are the contract between
// the Ghost runtime (which writes the documents) and GhostVault (which decides
// what to index and what to refuse to share), so they live here rather than
// being spelled twice.
const (
	// CollectionName is the default password-book collection, provisioned for
	// every tenant alongside "notes".
	CollectionName = "Password"

	// KeyringPath holds the data keys wrapped under the user's passphrase.
	KeyringPath = ".keyring"
	// RecoveryPath holds the same data keys wrapped under the recovery code, so a
	// forgotten passphrase does not mean a lost book.
	RecoveryPath = ".keyring.recovery"
	// SharingKeysPath contains only opaque, own-book-DEK encrypted private keys.
	SharingKeysPath = ".sharing-keys"
	MIMESharingKeys = "application/vnd.ghost.password-sharing-key+json"

	// EntryPrefix namespaces entry documents. Entries deliberately carry no file
	// extension: GhostVault's format resolution consults the extension before the
	// MIME type, so "gmail.com" as a leaf name would be read as an ".com" file.
	EntryPrefix = "entries/"

	// BundlePrefix namespaces bundles: named groups of same-kind entries. A
	// bundle holds only plaintext metadata and member entry paths, never a
	// secret, so it is stored unencrypted like an entry's searchable fields.
	BundlePrefix = "bundles/"

	// MIMEEntry and MIMEKeyring mark the two document kinds.
	MIMEEntry   = "application/vnd.ghost.password+json"
	MIMEKeyring = "application/vnd.ghost.keyring+json"
	MIMEBundle  = "application/vnd.ghost.password-bundle+json"

	// ContentFormat is the content_format both kinds are stored under. "data"
	// is reused rather than adding a new value, because the content_format CHECK
	// constraint is rewritten by every format migration and a new value would
	// make a rollback reject rows the newer binary had already written.
	ContentFormat = "data"

	// KeyringVerifier is sealed into the keyring so that a decodable blob with an
	// unexpected shape is distinguishable from a wrong passphrase.
	KeyringVerifier = "ghostvault-password-book-v1"
)

// IsInternalPath reports whether a password-book path is book infrastructure
// rather than a user entry. Such paths are hidden from note listings and must
// never be shared.
func IsInternalPath(path string) bool {
	p := strings.TrimPrefix(strings.TrimSpace(path), "/")
	return p == KeyringPath || p == RecoveryPath || p == SharingKeysPath || strings.HasPrefix(p, SharingKeysPath+"/")
}
