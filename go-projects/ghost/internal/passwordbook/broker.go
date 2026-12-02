package passwordbook

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"sort"
	"sync"
	"time"
)

const GrantTTL = 60 * time.Second

var (
	ErrApprovalRequired = errors.New("authenticated password-book approval required")
	ErrRequestNotFound  = errors.New("credential request expired or unavailable")
	ErrRequestLimit     = errors.New("too many pending credential requests")
	ErrInvalidOperation = errors.New("unsupported credential operation")
)

// BrowserTarget is a snapshot captured by the privileged browser bridge, never
// accepted as an authorization claim from a model or an approval request body.
type BrowserTarget struct {
	ConnectionID string `json:"connectionId"`
	TabID        int    `json:"tabId"`
	FrameID      int    `json:"frameId"`
	DocumentID   string `json:"documentId"`
	ElementID    string `json:"elementId"`
	Origin       string `json:"origin"`
	FormAction   string `json:"formAction"`
}

// CredentialRequest contains no credential material. The ID is a reference,
// not a grant: approval and execution require a bound authenticated UI session.
type CredentialRequest struct {
	ID          string         `json:"id"`
	Path        string         `json:"path"`
	Field       string         `json:"field"`
	Operation   string         `json:"operation"`
	Destination string         `json:"destination"`
	Method      string         `json:"method,omitempty"`
	Header      string         `json:"header,omitempty"`
	Scheme      string         `json:"scheme,omitempty"`
	Browser     *BrowserTarget `json:"browser,omitempty"`
	ExpiresAt   time.Time      `json:"expires_at"`
	Status      string         `json:"status"`
}

type pendingCredential struct {
	request    CredentialRequest
	book       Key
	version    string
	generation uint64
}

// Broker only stores references and single-use approvals in process memory.
// Restart drops all requests. No callback containing plaintext is persisted.
type Broker struct {
	mu      sync.Mutex
	epoch   uint64
	pending map[string]*pendingCredential
	now     func() time.Time
}

func NewBroker() *Broker {
	return &Broker{pending: make(map[string]*pendingCredential), now: time.Now}
}

func cloneCredentialRequest(r CredentialRequest) CredentialRequest {
	if r.Browser != nil {
		copy := *r.Browser
		r.Browser = &copy
	}
	return r
}

func (b *Broker) sweep() {
	for id, pending := range b.pending {
		if !b.now().Before(pending.request.ExpiresAt) {
			delete(b.pending, id)
		}
	}
}

func (b *Broker) Request(ctx context.Context, svc *Service, request CredentialRequest) (*CredentialRequest, error) {
	b.mu.Lock()
	epoch := b.epoch
	b.mu.Unlock()
	book, err := svc.key(ctx)
	if err != nil {
		return nil, err
	}
	entry, err := svc.Client.ReadEntry(ctx, request.Path)
	if err != nil {
		return nil, err
	}
	found := false
	for _, field := range entry.Summarize(request.Path).SecretFields {
		found = found || field == request.Field
	}
	if !found {
		return nil, ErrFieldNotFound
	}
	switch request.Operation {
	case "http_auth":
		if err := ValidateCredentialHTTP(request); err != nil {
			return nil, err
		}
		if request.Browser != nil {
			return nil, ErrInvalidOperation
		}
	case "browser_fill":
		if request.Browser == nil || request.Browser.ConnectionID == "" || request.Browser.DocumentID == "" ||
			request.Browser.ElementID == "" || request.Browser.TabID <= 0 || request.Browser.FrameID != 0 ||
			request.Destination != request.Browser.Origin || request.Method != "" || request.Header != "" || request.Scheme != "" {
			return nil, ErrInvalidOperation
		}
	default:
		return nil, ErrInvalidOperation
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, errors.New("credential request unavailable")
	}
	request.ID = base64.RawURLEncoding.EncodeToString(random[:])
	request.ExpiresAt = b.now().Add(GrantTTL)
	request.Status = "pending"
	// A tool has no human identity. The first authenticated, unlocked UI to
	// retrieve this request claims it; IDs alone can never approve it.
	book.PrincipalID, book.SessionID = "", ""
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweep()
	if b.epoch != epoch || ctx.Err() != nil {
		return nil, ErrRequestNotFound
	}
	count := 0
	for _, p := range b.pending {
		if p.book.AgentID == book.AgentID {
			count++
		}
	}
	if count >= 20 || len(b.pending) >= 1000 {
		return nil, ErrRequestLimit
	}
	b.pending[request.ID] = &pendingCredential{request: cloneCredentialRequest(request), book: book, version: EntryVersion(entry)}
	copy := cloneCredentialRequest(request)
	return &copy, nil
}

func sameBook(a, b Key) bool {
	return a.AgentID == b.AgentID && a.TenantID == b.TenantID && a.CollectionID == b.CollectionID
}

func (b *Broker) List(ctx context.Context, svc *Service) ([]CredentialRequest, error) {
	if _, ok := IdentityFromContext(ctx); !ok {
		return nil, ErrApprovalRequired
	}
	book, err := svc.key(ctx)
	if err != nil {
		return nil, err
	}
	// Polling approvals must not slide the unlock window.
	generation := svc.Sessions.Generation(book)
	if !svc.Sessions.Valid(book, generation) {
		return nil, ErrLocked
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweep()
	out := make([]CredentialRequest, 0)
	for id, p := range b.pending {
		if !sameBook(book, p.book) {
			continue
		}
		if p.book.PrincipalID == "" {
			p.book, p.generation = book, generation
		}
		if p.book != book {
			continue
		}
		if p.generation != generation {
			delete(b.pending, id)
			continue
		}
		if p.request.Status == "pending" {
			out = append(out, cloneCredentialRequest(p.request))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ExpiresAt.Before(out[j].ExpiresAt) })
	return out, nil
}

// ApproveAndUse consumes before decrypting or contacting a destination. Even an
// ambiguous network failure is not retried; another attempt needs new approval.
func (b *Broker) ApproveAndUse(ctx context.Context, svc *Service, id string, use func(context.Context, CredentialRequest, []byte) error) error {
	if _, ok := IdentityFromContext(ctx); !ok {
		return ErrApprovalRequired
	}
	book, err := svc.key(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.sweep()
	pending := b.pending[id]
	if pending == nil || pending.book != book || pending.request.Status != "pending" {
		b.mu.Unlock()
		return ErrRequestNotFound
	}
	pending.request.Status = "consumed"
	p := *pending
	p.request = cloneCredentialRequest(pending.request)
	b.mu.Unlock()

	// Revocation can remove an already-consumed request while it waits for the
	// book gate or reads/decrypts its field. The copied request is not authority
	// once its live record is gone. Never hold the broker lock during key use or
	// network I/O; a submission already dispatched cannot be recalled.
	current := func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.pending[id] == pending && pending.request.Status == "consumed" && b.now().Before(p.request.ExpiresAt)
	}
	err = svc.Sessions.WithBookOperation(ctx, book, func() error {
		if !current() {
			return ErrRequestNotFound
		}
		value, err := svc.revealVersionedField(ctx, p.request.Path, p.request.Field, p.version, p.generation)
		if err != nil {
			return err
		}
		if p.request.Field == FieldTOTP {
			code, err := GenerateTOTP(value, b.now())
			if err != nil {
				return err
			}
			value = code.Code
		}
		secret := []byte(value)
		defer clear(secret)
		if !svc.Sessions.Valid(book, p.generation) || ctx.Err() != nil {
			return ErrLocked
		}
		if !current() {
			return ErrRequestNotFound
		}
		return use(ctx, p.request, secret)
	})
	b.mu.Lock()
	if current := b.pending[id]; current == pending {
		if err != nil {
			current.request.Status = "failed"
		} else {
			current.request.Status = "completed"
		}
	}
	b.mu.Unlock()
	return err
}

func (b *Broker) Cancel(ctx context.Context, svc *Service, id string) error {
	if _, ok := IdentityFromContext(ctx); !ok {
		return ErrApprovalRequired
	}
	book, err := svc.key(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweep()
	p := b.pending[id]
	if p == nil || p.book != book || p.request.Status != "pending" {
		return ErrRequestNotFound
	}
	p.request.Status = "cancelled"
	return nil
}

func (b *Broker) Status(ctx context.Context, svc *Service, id string) (string, error) {
	book, err := svc.key(ctx)
	if err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweep()
	p := b.pending[id]
	if p == nil || !sameBook(book, p.book) {
		return "", ErrRequestNotFound
	}
	if p.generation != 0 && !svc.Sessions.Valid(p.book, p.generation) {
		delete(b.pending, id)
		return "", ErrRequestNotFound
	}
	return p.request.Status, nil
}

// RevokeBook removes even unclaimed requests across every agent and human scope
// sharing a physical book. Resolve the collection before taking the broker lock;
// revocation must never hold that lock across vault I/O. Rotation callers invoke
// this both before and after mutation, including failed or partial operations.
func (b *Broker) RevokeBook(ctx context.Context, svc *Service) error {
	book, err := svc.key(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// In-flight Request reads captured the previous epoch and cannot insert an
	// old request after this revocation. Existing unrelated books stay intact.
	b.epoch++
	for id, p := range b.pending {
		if physicalBook(p.book) == physicalBook(book) {
			delete(b.pending, id)
		}
	}
	return nil
}

func (b *Broker) RevokeAgent(agentID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Cancel in-flight creation too, without retaining per-agent tombstones.
	b.epoch++
	for id, p := range b.pending {
		if p.book.AgentID == agentID {
			delete(b.pending, id)
		}
	}
}
