package passwordbook

import (
	"context"
	"time"
)

type operationContextKey struct{}

type bookAttempt struct {
	key        Key
	generation uint64
}

// mutate serializes this physical book without holding the session map mutex.
// The epoch is captured before queueing, so a queued unlock cannot undo a lock.
func (s *Service) mutate(ctx context.Context, revokeBook bool, fn func(context.Context) error) error {
	k, err := s.key(ctx)
	if err != nil {
		return err
	}
	generation := s.Sessions.Generation(k)
	return s.Sessions.WithBookOperation(ctx, k, func() error {
		if !s.Sessions.Current(k, generation) || ctx.Err() != nil {
			return ErrLocked
		}
		if revokeBook {
			var ok bool
			generation, ok = s.Sessions.InvalidateBookIfCurrent(k, generation)
			if !ok {
				return ErrLocked
			}
		}
		return fn(context.WithValue(ctx, operationContextKey{}, bookAttempt{k, generation}))
	})
}

func (s *Service) checkAttempt(ctx context.Context) error {
	attempt, ok := ctx.Value(operationContextKey{}).(bookAttempt)
	if ctx.Err() != nil || (ok && !s.Sessions.Current(attempt.key, attempt.generation)) {
		return ErrLocked
	}
	return nil
}

func (s *Service) publishKeys(ctx context.Context, k Key, kr *Keyring) (time.Time, error) {
	attempt, ok := ctx.Value(operationContextKey{}).(bookAttempt)
	if !ok || attempt.key != k {
		return time.Time{}, ErrLocked
	}
	expires, ok := s.Sessions.unlockBookIfCurrent(k, attempt.generation, kr.Sessions(), kr.ActiveDEKID, kr.BookID)
	if !ok {
		return time.Time{}, ErrLocked
	}
	return expires, nil
}

func (s *Service) publishKeysForUnlock(ctx context.Context, kr *Keyring) (time.Time, error) {
	k, err := s.key(ctx)
	if err != nil {
		return time.Time{}, err
	}
	return s.publishKeys(ctx, k, kr)
}

func (s *Service) Init(ctx context.Context, passphrase string) (result *InitResult, err error) {
	err = s.mutate(ctx, false, func(ctx context.Context) error {
		result, err = s.init(ctx, passphrase)
		return err
	})
	return
}

func (s *Service) Unlock(ctx context.Context, passphrase, recoveryPhrase string) (expires time.Time, err error) {
	err = s.mutate(ctx, false, func(ctx context.Context) error {
		expires, err = s.unlock(ctx, passphrase, recoveryPhrase)
		return err
	})
	return
}

func (s *Service) Put(ctx context.Context, path string, input EntryInput) (result *Summary, err error) {
	err = s.mutate(ctx, false, func(ctx context.Context) error {
		result, err = s.put(ctx, path, input)
		return err
	})
	return
}

func (s *Service) Delete(ctx context.Context, path string) error {
	return s.mutate(ctx, false, func(ctx context.Context) error { return s.delete(ctx, path) })
}

func (s *Service) RotatePassphrase(ctx context.Context, oldPassphrase, newPassphrase string) (result *InitResult, err error) {
	err = s.mutate(ctx, true, func(ctx context.Context) error {
		result, err = s.rotatePassphrase(ctx, oldPassphrase, newPassphrase)
		return err
	})
	return
}

func (s *Service) ResetPassphrase(ctx context.Context, recoveryPhrase, newPassphrase string) (result *InitResult, err error) {
	err = s.mutate(ctx, true, func(ctx context.Context) error {
		result, err = s.resetPassphrase(ctx, recoveryPhrase, newPassphrase)
		return err
	})
	return
}

func (s *Service) RotateDEK(ctx context.Context, passphrase string) (result *RotateResult, err error) {
	err = s.mutate(ctx, true, func(ctx context.Context) error {
		result, err = s.rotateDEK(ctx, passphrase)
		return err
	})
	return
}
