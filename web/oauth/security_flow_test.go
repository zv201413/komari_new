package oauth

import (
	"sync"
	"testing"
)

func TestOAuthChallengeBoundedAndSingleUse(t *testing.T) {
	token, ok := NewChallenge("owner", "ip")
	if !ok {
		t.Fatal("creation failed")
	}
	if _, ok := Challenge(token, "other-ip"); ok {
		t.Fatal("cross-IP challenge accepted")
	}
	for i := 0; i < 10; i++ {
		if _, ok := Challenge(token, "ip"); !ok {
			t.Fatal("attempt budget exhausted early")
		}
	}
	if _, ok := Challenge(token, "ip"); ok {
		t.Fatal("attempt budget unbounded")
	}
	token, _ = NewChallenge("owner", "ip")
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ConsumeChallenge(token) {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if success != 1 {
		t.Fatalf("challenge consumed %d times", success)
	}
}
