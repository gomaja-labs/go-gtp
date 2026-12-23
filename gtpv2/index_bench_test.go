package gtpv2

import (
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/gomaja-labs/go-gtp/gtpv2/message"
)

type discardWrites struct{ net.PacketConn }

func (discardWrites) WriteTo(b []byte, _ net.Addr) (int, error) { return len(b), nil }

func BenchmarkConnectionIndex(b *testing.B) {
	const size = 1024
	c, p := testConnection(b)
	c.pktConn = discardWrites{p}
	if err := c.SetRetransmission(time.Hour, 0); err != nil {
		b.Fatal(err)
	}
	peer := testPeer()
	for i := 1; i <= size; i++ {
		c.RegisterSession(uint32(i), testSession(strconv.Itoa(i)))
		if _, err := c.EchoRequest(peer); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("Sequence", func(b *testing.B) {
		for b.Loop() {
			c.IncSequence()
		}
	})
	b.Run("UnmatchedReply", func(b *testing.B) {
		for b.Loop() {
			if c.matchReply(peer, size+1, message.MsgTypeEchoResponse) {
				b.Fatal("unexpected match")
			}
		}
	})
	b.Run("RegisterAndMatch", func(b *testing.B) {
		req := message.NewEchoRequest(size + 1)
		payload, err := req.Marshal()
		if err != nil {
			b.Fatal(err)
		}
		for b.Loop() {
			if err := c.sendReliable(req, payload, peer); err != nil {
				b.Fatal(err)
			}
			if !c.matchReply(peer, size+1, message.MsgTypeEchoResponse) {
				b.Fatal("reply lost")
			}
		}
	})
	b.Run("IMSI", func(b *testing.B) {
		for b.Loop() {
			if _, err := c.GetSessionByIMSI("512"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Remap", func(b *testing.B) {
		s := testSession("new")
		id := uint32(size + 1)
		for b.Loop() {
			c.RegisterSession(id, s)
			id ^= 1 << 16
		}
		c.RemoveSession(s)
	})
	b.Run("RegisterRemove", func(b *testing.B) {
		s := testSession("new")
		for b.Loop() {
			c.RegisterSession(size+1, s)
			c.RemoveSession(s)
		}
	})
}
