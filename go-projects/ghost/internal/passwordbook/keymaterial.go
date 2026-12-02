package passwordbook

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"path"
	"strings"
	"unicode/utf8"
)

// Key formats stored on a key entry (kind ssh_key). The kind id stays ssh_key
// so existing entries, filters, and tools keep working; the format says whether
// the sealed material is an SSH key, a PEM/RSA pair, a PKCS#12 bundle, a PGP
// key, or some other key file.
const (
	KeyFormatOpenSSH = "openssh"
	KeyFormatPEM     = "pem"
	KeyFormatPKCS12  = "pkcs12"
	KeyFormatPGP     = "pgp"
	KeyFormatOther   = "other"

	KeyEncodingText   = "text"
	KeyEncodingBase64 = "base64"

	// maxKeyMaterialBytes caps one key file. Sharing seals at most 256 KiB per
	// field; 128 KiB of plaintext leaves room for encryption overhead.
	maxKeyMaterialBytes = 128 << 10
	maxKeyFilenameRunes = 255
)

var (
	ErrUnknownKeyFormat    = errors.New("unknown key format")
	ErrUnknownKeyEncoding  = errors.New("unknown key encoding")
	ErrKeyMaterialTooLarge = errors.New("key file must be 128 KB or smaller")
	ErrInvalidKeyMaterial  = errors.New("key file is not valid")
	ErrKeyFilename         = errors.New("key filename is too long")
)

func knownKeyFormat(format string) bool {
	switch format {
	case KeyFormatOpenSSH, KeyFormatPEM, KeyFormatPKCS12, KeyFormatPGP, KeyFormatOther:
		return true
	default:
		return false
	}
}

// validateKeyFiles checks format, encoding, filenames, and size. It does not
// fill in detected metadata; seal does that once an existing entry is available.
func validateKeyFiles(in *EntryInput) error {
	if _, err := cleanKeyFilename(in.PrivateFilename); err != nil {
		return err
	}
	if _, err := cleanKeyFilename(in.PublicFilename); err != nil {
		return err
	}
	format := strings.ToLower(strings.TrimSpace(in.KeyFormat))
	if format != "" && !knownKeyFormat(format) {
		return ErrUnknownKeyFormat
	}
	priv := strings.TrimSpace(in.PrivateKey)
	if priv != "" {
		enc, err := normalizeKeyEncoding(in.PrivateEncoding, in.PrivateFilename, priv)
		if err != nil {
			return err
		}
		if err := checkKeySize(priv, enc); err != nil {
			return err
		}
	} else if strings.TrimSpace(in.PrivateEncoding) != "" {
		if _, err := normalizeKeyEncoding(in.PrivateEncoding, "", "x"); err != nil {
			return err
		}
	}
	if len(strings.TrimSpace(in.PublicKey)) > maxKeyMaterialBytes {
		return ErrKeyMaterialTooLarge
	}
	return nil
}

// prepareSSHKey normalizes a key entry before it is sealed.
//
// Empty secret material on update keeps the prior filename, encoding, and
// format. A new private key replaces those. Format and algorithm are filled
// from the file contents only when the caller left them blank, so an explicit
// "other" is not rewritten just because the PEM header was recognized.
func prepareSSHKey(in *EntryInput, existing *Entry) error {
	if err := validateKeyFiles(in); err != nil {
		return err
	}
	privName, err := cleanKeyFilename(in.PrivateFilename)
	if err != nil {
		return err
	}
	pubName, err := cleanKeyFilename(in.PublicFilename)
	if err != nil {
		return err
	}
	format := strings.ToLower(strings.TrimSpace(in.KeyFormat))
	priv := strings.TrimSpace(in.PrivateKey)
	pub := strings.TrimSpace(in.PublicKey)
	keyType := strings.TrimSpace(in.KeyType)
	fingerprint := strings.TrimSpace(in.Fingerprint)

	var encoding string
	if priv != "" {
		encoding, err = normalizeKeyEncoding(in.PrivateEncoding, privName, priv)
		if err != nil {
			return err
		}
		detected := detectPrivateKey(priv, privName, encoding)
		if format == "" {
			format = detected.format
		}
		if keyType == "" {
			keyType = detected.keyType
		}
		if encoding == "" {
			encoding = detected.encoding
		}
	} else if existing != nil {
		if format == "" {
			format = existing.KeyFormat
		}
		encoding = strings.TrimSpace(in.PrivateEncoding)
		if encoding == KeyEncodingText {
			encoding = ""
		}
		if encoding == "" {
			encoding = existing.PrivateEncoding
		}
		if privName == "" {
			privName = existing.PrivateFilename
		}
	}

	if pub != "" {
		detected := detectPublicKey(pub, pubName)
		if format == "" {
			format = detected.format
		}
		if keyType == "" {
			keyType = detected.keyType
		}
		if fingerprint == "" {
			fingerprint = detected.fingerprint
		}
	}
	if existing != nil && pub == strings.TrimSpace(existing.PublicKey) && pubName == "" {
		pubName = existing.PublicFilename
	}

	if encoding == KeyEncodingText {
		encoding = ""
	}
	in.KeyFormat = format
	in.KeyType = keyType
	in.Fingerprint = fingerprint
	in.PrivateEncoding = encoding
	in.PrivateFilename = privName
	in.PublicFilename = pubName
	in.PrivateKey = priv
	in.PublicKey = pub
	return nil
}

func normalizeKeyEncoding(encoding, filename, material string) (string, error) {
	encoding = strings.ToLower(strings.TrimSpace(encoding))
	if encoding == KeyEncodingText {
		encoding = ""
	}
	if encoding != "" && encoding != KeyEncodingBase64 {
		return "", ErrUnknownKeyEncoding
	}
	if encoding == "" && material != "" && isPKCS12Name(filename) {
		encoding = KeyEncodingBase64
	}
	return encoding, nil
}

func checkKeySize(material, encoding string) error {
	if encoding == KeyEncodingBase64 {
		raw, err := decodeBase64Key(material)
		if err != nil {
			return ErrInvalidKeyMaterial
		}
		if len(raw) > maxKeyMaterialBytes {
			return ErrKeyMaterialTooLarge
		}
		return nil
	}
	if len(material) > maxKeyMaterialBytes {
		return ErrKeyMaterialTooLarge
	}
	return nil
}

func decodeBase64Key(material string) ([]byte, error) {
	compact := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, material)
	if compact == "" {
		return nil, errors.New("empty")
	}
	if raw, err := base64.StdEncoding.DecodeString(compact); err == nil {
		return raw, nil
	}
	return base64.RawStdEncoding.DecodeString(compact)
}

func cleanKeyFilename(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	if name == "." || name == ".." || name == "/" {
		return "", nil
	}
	if utf8.RuneCountInString(name) > maxKeyFilenameRunes {
		return "", ErrKeyFilename
	}
	return name, nil
}

type detectedKey struct {
	format      string
	keyType     string
	encoding    string
	fingerprint string
}

func detectPrivateKey(material, filename, encoding string) detectedKey {
	if encoding == KeyEncodingBase64 || isPKCS12Name(filename) {
		return detectedKey{format: KeyFormatPKCS12, encoding: KeyEncodingBase64}
	}
	switch pemType(material) {
	case "OPENSSH PRIVATE KEY":
		return detectedKey{format: KeyFormatOpenSSH, encoding: KeyEncodingText}
	case "RSA PRIVATE KEY":
		return detectedKey{format: KeyFormatPEM, keyType: "rsa", encoding: KeyEncodingText}
	case "EC PRIVATE KEY":
		return detectedKey{format: KeyFormatPEM, keyType: "ecdsa", encoding: KeyEncodingText}
	case "PRIVATE KEY":
		return detectedKey{format: KeyFormatPEM, keyType: pkcs8PrivateType(material), encoding: KeyEncodingText}
	case "ENCRYPTED PRIVATE KEY":
		return detectedKey{format: KeyFormatPEM, keyType: "pkcs8", encoding: KeyEncodingText}
	case "PGP PRIVATE KEY BLOCK":
		return detectedKey{format: KeyFormatPGP, encoding: KeyEncodingText}
	}
	lower := strings.ToLower(filename)
	if strings.HasSuffix(lower, ".pem") || strings.HasSuffix(lower, ".key") {
		return detectedKey{format: KeyFormatPEM, encoding: KeyEncodingText}
	}
	return detectedKey{encoding: KeyEncodingText}
}

func detectPublicKey(material, filename string) detectedKey {
	if fp, keyType, ok := opensshFingerprint(material); ok {
		return detectedKey{format: KeyFormatOpenSSH, keyType: keyType, fingerprint: fp}
	}
	switch pemType(material) {
	case "CERTIFICATE":
		return detectedKey{format: KeyFormatPEM, fingerprint: certificateFingerprint(material)}
	case "RSA PUBLIC KEY":
		return detectedKey{format: KeyFormatPEM, keyType: "rsa"}
	case "PUBLIC KEY":
		return detectedKey{format: KeyFormatPEM, keyType: pkixPublicType(material)}
	case "PGP PUBLIC KEY BLOCK":
		return detectedKey{format: KeyFormatPGP}
	}
	lower := strings.ToLower(filename)
	if strings.HasSuffix(lower, ".crt") || strings.HasSuffix(lower, ".cer") {
		return detectedKey{format: KeyFormatPEM}
	}
	return detectedKey{}
}

func pemType(material string) string {
	block, _ := pem.Decode([]byte(material))
	if block == nil {
		return ""
	}
	return block.Type
}

func pkcs8PrivateType(material string) string {
	block, _ := pem.Decode([]byte(material))
	if block == nil {
		return "pkcs8"
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return "pkcs8"
	}
	return privateKeyType(key)
}

func pkixPublicType(material string) string {
	block, _ := pem.Decode([]byte(material))
	if block == nil {
		return ""
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return ""
	}
	return privateKeyType(key)
}

func privateKeyType(key any) string {
	switch key.(type) {
	case *rsa.PrivateKey, *rsa.PublicKey:
		return "rsa"
	case *ecdsa.PrivateKey, *ecdsa.PublicKey:
		return "ecdsa"
	case ed25519.PrivateKey, ed25519.PublicKey:
		return "ed25519"
	default:
		return "pkcs8"
	}
}

func opensshFingerprint(material string) (fingerprint, keyType string, ok bool) {
	line := firstNonEmptyLine(material)
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return "", "", false
	}
	algo := fields[0]
	if algo != "ssh-ed25519" && algo != "ssh-rsa" && algo != "ssh-dss" && !strings.HasPrefix(algo, "ecdsa-") && !strings.HasPrefix(algo, "ssh-") {
		return "", "", false
	}
	blob, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil || len(blob) == 0 {
		return "", "", false
	}
	sum := sha256.Sum256(blob)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:]), opensshAlgoName(algo), true
}

func opensshAlgoName(algo string) string {
	switch {
	case algo == "ssh-ed25519":
		return "ed25519"
	case algo == "ssh-rsa":
		return "rsa"
	case algo == "ssh-dss":
		return "dsa"
	case strings.HasPrefix(algo, "ecdsa-"):
		return "ecdsa"
	default:
		return strings.TrimPrefix(algo, "ssh-")
	}
}

func certificateFingerprint(material string) string {
	rest := []byte(material)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return ""
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return ""
		}
		sum := sha256.Sum256(block.Bytes)
		return "SHA256:" + hex.EncodeToString(sum[:])
	}
}

func firstNonEmptyLine(material string) string {
	for _, line := range strings.Split(material, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

func isPKCS12Name(filename string) bool {
	lower := strings.ToLower(filename)
	return strings.HasSuffix(lower, ".p12") || strings.HasSuffix(lower, ".pfx")
}
