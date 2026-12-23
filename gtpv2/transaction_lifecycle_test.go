package gtpv2

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gomaja-labs/go-gtp/gtpv2/ie"
	"github.com/gomaja-labs/go-gtp/gtpv2/message"
)

func TestTimerStartsAfterWrite(t *testing.T) {
	for _, piggy := range []bool{false, true} {
		for _, immediate := range []bool{false, true} {
			name := "ordinary"
			if piggy {
				name = "piggyback"
			}
			if immediate {
				name += "/immediate"
			}
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					c, p := testConnection(t)
					if err := c.SetRetransmission(time.Second, 1); err != nil {
						t.Fatal(err)
					}
					failed := make(chan error, 1)
					c.SetErrorHandler(func(err error) { failed <- err })
					var msg message.Message = message.NewEchoRequest(7, ie.NewRecovery(0))
					typ := message.MsgTypeEchoResponse
					if piggy {
						msg = message.NewCreateSessionResponse(1, 1, ie.NewCause(16, 0, 0, 0, nil))
						msg.GetHeader().Piggybacked = message.NewCreateBearerRequest(1, 7)
						typ = message.MsgTypeCreateBearerResponse
					}
					raw := mustMarshal(t, msg)
					entered, release := make(chan struct{}, 2), make(chan struct{})
					p.hook = func([]byte) error { entered <- struct{}{}; <-release; return nil }
					result := make(chan error, 1)
					go func() { result <- c.SendRawTo(raw, testPeer()) }()
					<-entered
					time.Sleep(3 * time.Second)
					if len(entered) != 0 || len(failed) != 0 {
						t.Error("timer fired before the initial write completed")
					}
					if immediate && !c.matchReply(testPeer(), 7, typ) {
						t.Error("reply lost during write")
					}
					close(release)
					if err := <-result; err != nil {
						t.Fatal(err)
					}
					time.Sleep(time.Second - time.Nanosecond)
					p.mu.Lock()
					writes := len(p.writes)
					p.mu.Unlock()
					if writes != 1 {
						t.Fatalf("early retry: %d writes", writes)
					}
					time.Sleep(time.Nanosecond)
					synctest.Wait()
					if immediate {
						if len(p.writes) != 1 || len(c.transactions) != 0 {
							t.Fatal("completed transaction rearmed")
						}
					} else if len(p.writes) != 2 || !c.matchReply(testPeer(), 7, typ) {
						t.Fatal("missing retry or correlation after write")
					}
				})
			})
		}
	}
}

func TestTransactionLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, p := testConnection(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stopped := make(chan error, 1)
		go func() { stopped <- c.Serve(ctx) }()
		synctest.Wait()
		if err := c.SetRetransmission(time.Second, 0); err != nil {
			t.Fatal(err)
		}
		failed := make(chan error, 1)
		c.SetErrorHandler(func(err error) { failed <- err })
		raw := mustMarshal(t, message.NewEchoRequest(23, ie.NewRecovery(0)))
		send := func() {
			t.Helper()
			if err := c.SendRawTo(raw, testPeer()); err != nil {
				t.Fatal(err)
			}
		}
		send()
		p.input <- testDatagram{b: mustMarshal(t, message.NewEchoResponse(23, ie.NewRecovery(0)))}
		synctest.Wait()
		send()
		time.Sleep(time.Second)
		if err := <-failed; !errors.Is(err, ErrTimeout) {
			t.Fatal(err)
		}
		send()
		cancel()
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if err := c.Close(); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		time.Sleep(2 * time.Second)
		if len(c.transactions) != 0 || len(failed) != 0 || len(p.writes) != 3 {
			t.Fatal("outstanding work after close")
		}
		if err := c.SendRawTo(raw, testPeer()); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("send after close: %v", err)
		}
	})
}

func TestLateWriteResultAfterSequenceReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, p := testConnection(t)
		raw := mustMarshal(t, message.NewEchoRequest(31, ie.NewRecovery(0)))
		entered, release := make(chan struct{}), make(chan struct{})
		// Finish the old write with an error after its response has arrived
		// and a second exchange has claimed the same key.
		first := true
		p.hook = func([]byte) error {
			if first {
				first = false
				close(entered)
				<-release
				return net.ErrClosed
			}
			return nil
		}
		result := make(chan error, 1)
		go func() { result <- c.SendRawTo(raw, testPeer()) }()
		<-entered
		if !c.matchReply(testPeer(), 31, message.MsgTypeEchoResponse) {
			t.Error("original request not registered")
		}
		if err := c.SendRawTo(raw, testPeer()); err != nil {
			t.Error(err)
		}
		close(release)
		if err := <-result; !errors.Is(err, net.ErrClosed) {
			t.Fatal(err)
		}
		if !c.matchReply(testPeer(), 31, message.MsgTypeEchoResponse) {
			t.Fatal("old write removed replacement")
		}
		if len(c.sequenceOwners) != 0 {
			t.Fatal("sequence ownership outlived both requests")
		}
	})
}

func TestCloseDuringInitialWrite(t *testing.T) {
	c, p := testConnection(t)
	entered := make(chan struct{})
	p.hook = func([]byte) error { close(entered); <-p.done; return net.ErrClosed }
	result := make(chan error, 1)
	go func() { _, err := c.EchoRequest(testPeer()); result <- err }()
	<-entered
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	if len(c.transactions) != 0 || len(c.sequenceOwners) != 0 {
		t.Fatal("write left live transaction after close")
	}
}
