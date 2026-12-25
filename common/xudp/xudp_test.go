package xudp

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"lukechampine.com/blake3"
)

func TestXudpReadWrite(t *testing.T) {
	addr, _ := net.ParseDestination("tcp:127.0.0.1:1345")
	mb := make(buf.MultiBuffer, 0, 16)
	m := buf.MultiBufferContainer{
		MultiBuffer: mb,
	}
	var arr [8]byte
	writer := NewPacketWriter(&m, addr, arr)

	source := make(buf.MultiBuffer, 0, 16)
	b := buf.New()
	b.WriteByte('a')
	b.UDP = &addr
	source = append(source, b)
	writer.WriteMultiBuffer(source)

	reader := NewPacketReader(&m)
	dest, err := reader.ReadMultiBuffer()
	common.Must(err)
	if dest[0].Byte(0) != 'a' {
		t.Error("failed to parse xudp buffer")
	}
	if dest[0].UDP.Port != 1345 {
		t.Error("failed to parse xudp buffer")
	}
}

func referenceGlobalID(source net.Destination, key []byte) [8]byte {
	h := blake3.New(8, key)
	h.Write([]byte(source.String()))
	var id [8]byte
	copy(id[:], h.Sum(nil))
	return id
}

func globalIDTestContext(source net.Destination) context.Context {
	return session.ContextWithInbound(context.Background(), &session.Inbound{
		Name:   "socks",
		Source: source,
	})
}

func TestGetGlobalIDCacheHit(t *testing.T) {
	source := net.UDPDestination(net.IPAddress([]byte{192, 0, 2, 1}), 5353)
	ctx := globalIDTestContext(source)
	want := referenceGlobalID(source, ensureBaseKey())

	if got := GetGlobalID(ctx); got != want {
		t.Fatalf("first call = %v, want %v", got, want)
	}
	entry := globalIDCache.Load()
	if entry == nil {
		t.Fatal("cache entry not populated")
	}

	if got := GetGlobalID(ctx); got != want {
		t.Fatalf("second call = %v, want %v", got, want)
	}
	// A hit must not replace the cached entry.
	if globalIDCache.Load() != entry {
		t.Fatal("cache entry replaced on hit")
	}
}

func TestGetGlobalIDSourceChange(t *testing.T) {
	sourceA := net.UDPDestination(net.IPAddress([]byte{192, 0, 2, 1}), 5353)
	sourceB := net.UDPDestination(net.DomainAddress("example.com"), 53)
	key := ensureBaseKey()
	wantA := referenceGlobalID(sourceA, key)
	wantB := referenceGlobalID(sourceB, key)

	ctxA := globalIDTestContext(sourceA)
	ctxB := globalIDTestContext(sourceB)

	// The single-slot cache thrashes on alternating sources, but every
	// result must still match the reference for its own source.
	if got := GetGlobalID(ctxA); got != wantA {
		t.Fatalf("A = %v, want %v", got, wantA)
	}
	if got := GetGlobalID(ctxB); got != wantB {
		t.Fatalf("B = %v, want %v", got, wantB)
	}
	if got := GetGlobalID(ctxA); got != wantA {
		t.Fatalf("A again = %v, want %v", got, wantA)
	}
}

func TestGetGlobalIDConcurrent(t *testing.T) {
	key := ensureBaseKey()
	sources := []net.Destination{
		net.UDPDestination(net.IPAddress([]byte{192, 0, 2, 1}), 5353),
		net.UDPDestination(net.IPAddress([]byte{198, 51, 100, 7}), 443),
		net.UDPDestination(net.DomainAddress("example.com"), 53),
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(sources))
	for i := range sources {
		ctx := globalIDTestContext(sources[i])
		want := referenceGlobalID(sources[i], key)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 500; j++ {
				if got := GetGlobalID(ctx); got != want {
					errCh <- fmt.Errorf("source %d: got %v, want %v", i, got, want)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func TestGetGlobalIDKeyReload(t *testing.T) {
	source := net.UDPDestination(net.IPAddress([]byte{192, 0, 2, 1}), 5353)
	ctx := globalIDTestContext(source)

	oldKey := ensureBaseKey()
	if got := GetGlobalID(ctx); got != referenceGlobalID(source, oldKey) {
		t.Fatal("mismatch with the original base key")
	}
	entryBefore := globalIDCache.Load()

	newKey := []byte("reload-test-key-0123456789abcdef")
	baseKey.Store(newKey)
	defer baseKey.Store(oldKey)

	if got := GetGlobalID(ctx); got != referenceGlobalID(source, newKey) {
		t.Fatal("stale global ID returned after base key reload")
	}
	if globalIDCache.Load() == entryBefore {
		t.Fatal("cache entry not invalidated by base key reload")
	}
}

func BenchmarkGetGlobalID(b *testing.B) {
	inbound := &session.Inbound{
		Name:   "socks",
		Source: net.UDPDestination(net.IPAddress([]byte{192, 0, 2, 1}), 5353),
	}
	ctx := session.ContextWithInbound(context.Background(), inbound)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		GetGlobalID(ctx)
	}
}
