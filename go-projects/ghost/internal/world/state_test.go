package world_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/world"
)

func TestStateSetIfAbsent(t *testing.T) {
	t.Parallel()
	state, err := world.NewState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	created, err := state.SetIfAbsent("daily", "first")
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("first claim was denied")
	}
	created, err = state.SetIfAbsent("daily", "second")
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("second claim succeeded")
	}
	if got, _ := state.Get("daily"); got != "first" {
		t.Fatalf("state value = %q, want first", got)
	}
}

func TestStateSetIfAbsentConcurrent(t *testing.T) {
	t.Parallel()
	state, err := world.NewState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	const contenders = 32
	start := make(chan struct{})
	results := make(chan bool, contenders)
	errs := make(chan error, contenders)
	var wg sync.WaitGroup
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			created, err := state.SetIfAbsent("daily", fmt.Sprintf("claim-%d", i))
			results <- created
			errs <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)

	winners := 0
	for created := range results {
		if created {
			winners++
		}
	}
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if winners != 1 {
		t.Fatalf("claim winners = %d, want 1", winners)
	}
}
