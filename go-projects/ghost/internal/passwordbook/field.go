package passwordbook

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrFieldNotFound = errors.New("secret field not found")
	ErrEntryChanged  = errors.New("entry changed; request approval again")
	ErrInvalidTOTP   = errors.New("invalid TOTP configuration")
)

// EntryVersion hashes ciphertext and metadata, not plaintext or a password hash.
// Timestamp precision alone cannot distinguish two edits within one second.
func EntryVersion(entry *Entry) string {
	body, _ := json.Marshal(entry)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

type RevealedField struct {
	Path  string `json:"path"`
	Field string `json:"field"`
	Value string `json:"value"`
}

func (s *Service) RevealField(ctx context.Context, path, field string) (*RevealedField, error) {
	value, err := s.revealVersionedField(ctx, path, field, "", 0)
	if err != nil {
		return nil, err
	}
	return &RevealedField{Path: path, Field: field, Value: value}, nil
}

func (s *Service) revealVersionedField(ctx context.Context, path, field, version string, generation uint64) (string, error) {
	k, err := s.key(ctx)
	if err != nil {
		return "", err
	}
	return s.revealBoundVersionedField(ctx, k, path, field, version, generation)
}

// revealBoundVersionedField checks and decrypts the SAME encrypted snapshot, with
// no second physical-book resolution. Broker callers retain their operation gate
// and generation; reference callers supply the book verified against the URI.
func (s *Service) revealBoundVersionedField(ctx context.Context, k Key, path, field, version string, generation uint64) (string, error) {
	sess, ok := s.Sessions.Get(k)
	if !ok {
		return "", ErrLocked
	}
	defer sess.Release()
	if generation != 0 && sess.Generation != generation {
		return "", ErrLocked
	}
	entry, err := s.Client.readBoundEntry(ctx, k.TenantID, k.CollectionID, path)
	if err != nil {
		return "", err
	}
	if version != "" && EntryVersion(entry) != version {
		return "", ErrEntryChanged
	}
	dek, ok := sess.DEKFor(entry.DEKID)
	if !ok {
		return "", ErrUnknownDEK
	}
	if ctx.Err() != nil || !s.Sessions.Valid(k, sess.Generation) {
		return "", ErrLocked
	}
	value, err := entry.RevealField(dek, path, field)
	if err != nil {
		return "", err
	}
	if ctx.Err() != nil || !s.Sessions.Valid(k, sess.Generation) {
		return "", ErrLocked
	}
	return value, nil
}

// GeneratePassword returns a uniformly sampled password to the trusted UI only.
func GeneratePassword(length int) (string, error) {
	if length == 0 {
		length = 24
	}
	if length < 16 || length > 128 {
		return "", errors.New("password length must be between 16 and 128")
	}
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#$%&*+-=?"
	out := make([]byte, length)
	defer clear(out)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", errors.New("password generation failed")
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out), nil
}

type TOTPCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) TOTP(ctx context.Context, path string) (*TOTPCode, error) {
	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	generation := s.Sessions.Generation(k)
	seed, err := s.revealVersionedField(ctx, path, FieldTOTP, "", generation)
	if err != nil {
		return nil, err
	}
	code, err := GenerateTOTP(seed, s.now())
	if !s.Sessions.Valid(k, generation) {
		return nil, ErrLocked
	}
	return code, err
}

// GenerateTOTP accepts legacy bare base32 seeds and standard otpauth URIs.
// The seed never needs to leave the trusted runtime to compute a login code.
func GenerateTOTP(seed string, now time.Time) (*TOTPCode, error) {
	if len(seed) > 4096 || now.Unix() < 0 {
		return nil, ErrInvalidTOTP
	}
	period, digits := 30, 6
	algorithm := sha1.New
	if strings.HasPrefix(seed, "otpauth://") {
		u, err := url.Parse(seed)
		if err != nil || u.Host != "totp" || u.User != nil {
			return nil, ErrInvalidTOTP
		}
		q := u.Query()
		seed = q.Get("secret")
		if raw := q.Get("period"); raw != "" {
			period, err = strconv.Atoi(raw)
			if err != nil || period < 15 || period > 120 {
				return nil, ErrInvalidTOTP
			}
		}
		if raw := q.Get("digits"); raw != "" {
			digits, err = strconv.Atoi(raw)
			if err != nil || (digits != 6 && digits != 8) {
				return nil, ErrInvalidTOTP
			}
		}
		switch strings.ToUpper(q.Get("algorithm")) {
		case "", "SHA1":
		case "SHA256":
			algorithm = sha256.New
		case "SHA512":
			algorithm = sha512.New
		default:
			return nil, ErrInvalidTOTP
		}
	}
	seed = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(seed), " ", ""))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(seed, "="))
	if err != nil || len(key) == 0 || len(key) > 1024 {
		return nil, ErrInvalidTOTP
	}
	defer clear(key)
	counter := uint64(now.Unix() / int64(period))
	var input [8]byte
	binary.BigEndian.PutUint64(input[:], counter)
	mac := hmac.New(algorithm, key)
	_, _ = mac.Write(input[:])
	digest := mac.Sum(nil)
	defer clear(digest)
	offset := digest[len(digest)-1] & 15
	value := binary.BigEndian.Uint32(digest[offset:offset+4]) & 0x7fffffff
	modulus := uint32(1_000_000)
	if digits == 8 {
		modulus = 100_000_000
	}
	return &TOTPCode{
		Code:      fmt.Sprintf("%0*d", digits, value%modulus),
		ExpiresAt: time.Unix((int64(counter)+1)*int64(period), 0).UTC(),
	}, nil
}
