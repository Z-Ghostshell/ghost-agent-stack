package api

import (
	"sync"
	"testing"
	"time"
)

func TestPendingDialogTurnsRunAware(t *testing.T) {
	var turns pendingDialogTurns
	turns.Store("a1", &dialogTurn{runID: "r1", dialogID: "d1", content: "one"})
	turns.Store("a1", &dialogTurn{runID: "r2", dialogID: "d1", content: "two"})
	turns.UpdateContent("a1", "r1", "d1", "updated")

	if got := turns.Take("a1", "r2", "d1"); got == nil || got.content != "two" {
		t.Fatalf("r2 = %#v", got)
	}
	if got := turns.Take("a1", "r1", "d1"); got == nil || got.content != "updated" {
		t.Fatalf("r1 = %#v", got)
	}
}

func TestPendingDialogTurnsAreAgentScoped(t *testing.T) {
	var turns pendingDialogTurns
	turns.Store("a1", &dialogTurn{runID: "r1", dialogID: "d1", content: "one"})
	turns.Store("a2", &dialogTurn{runID: "r1", dialogID: "d2", content: "two"})

	if got := turns.Take("a2", "r1", "d2"); got == nil || got.content != "two" {
		t.Fatalf("a2 r1 = %#v", got)
	}
	if got := turns.Take("a1", "r1", "d1"); got == nil || got.content != "one" {
		t.Fatalf("a1 r1 = %#v", got)
	}
}

func TestPendingDialogTurnsDiscard(t *testing.T) {
	var turns pendingDialogTurns
	turns.Store("a1", &dialogTurn{runID: "r1", dialogID: "d1", content: "cancel me"})
	turns.Discard("a1", "r1", "d1")
	if got := turns.Take("a1", "r1", "d1"); got != nil {
		t.Fatalf("discarded turn = %#v", got)
	}
}

func TestDialogPersistenceLockSerializesPersistence(t *testing.T) {
	var lock dialogPersistenceLock
	unlock := lock.Lock()
	acquired := make(chan struct{})
	var once sync.Once
	go func() {
		unlockSecond := lock.Lock()
		once.Do(func() { close(acquired) })
		unlockSecond()
	}()

	select {
	case <-acquired:
		t.Fatal("second persistence acquired the dialog lock early")
	case <-time.After(20 * time.Millisecond):
	}
	unlock()
	select {
	case <-acquired:
	case <-time.After(time.Second):
		t.Fatal("second persistence did not acquire the released dialog lock")
	}
}

func TestPendingDialogTurnsLegacy(t *testing.T) {
	var turns pendingDialogTurns
	turns.Store("a1", &dialogTurn{dialogID: "d1", content: "original"})
	turns.UpdateContent("a1", "", "other", "ignored")
	turns.UpdateContent("a1", "", "d1", "updated")
	if got := turns.Take("a1", "", "d1"); got == nil || got.content != "updated" {
		t.Fatalf("legacy turn = %#v", got)
	}
}
