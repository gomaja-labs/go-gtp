package gtpv2

import (
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gomaja-labs/go-gtp/gtpv2/message"
)

func TestWaitMessageWithoutArrivals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewSession(nil, nil)
		if err := PassMessageTo(s, message.NewEchoResponse(7)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(pendingMessageTTL)
		if got, err := s.WaitMessage(7, 0); got != nil || !errors.Is(err, ErrTimeout) {
			t.Fatalf("expired reply: %v, %v", got, err)
		}
		for seq := uint32(0); seq < 3*maxPendingMessages; seq++ {
			if _, err := s.WaitMessage(seq, 0); !errors.Is(err, ErrTimeout) {
				t.Fatal(err)
			}
		}
		if len(s.abandoned) != maxPendingMessages || s.abandonedOrder.Len() != maxPendingMessages {
			t.Fatalf("kept %d abandoned sequences", len(s.abandoned))
		}
		if _, ok := s.abandoned[3*maxPendingMessages-1]; !ok {
			t.Fatal("lost newest timeout")
		}
		time.Sleep(pendingMessageTTL)
		if _, err := s.WaitMessage(42, 0); !errors.Is(err, ErrTimeout) || len(s.abandoned) != 1 {
			t.Fatalf("remaining timeouts: %d, %v", len(s.abandoned), err)
		}
	})
}

func TestRemoveBearerByEBIConcurrentReplacement(t *testing.T) {
	s := NewSession(nil, nil)
	old, replacement := NewBearer(5, "", nil), NewBearer(6, "", nil)
	for range 1000 {
		s.AddBearer("data", old)
		var wg sync.WaitGroup
		wg.Go(func() { s.RemoveBearerByEBI(5) })
		wg.Go(func() { s.AddBearer("data", replacement) })
		wg.Wait()
		if got, err := s.LookupBearerByName("data"); err != nil || got != replacement {
			t.Fatalf("replacement lost: %v, %v", got, err)
		}
	}
	s.RemoveBearerByEBI(6)
	if _, err := s.LookupBearerByName("data"); err == nil {
		t.Fatal("matched bearer still present")
	}
}
