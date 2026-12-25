package buf_test

import (
	"crypto/tls"
	"io"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/testing/servers/tcp"
)

func TestWriterCreation(t *testing.T) {
	tcpServer := tcp.Server{}
	dest, err := tcpServer.Start()
	if err != nil {
		t.Fatal("failed to start tcp server: ", err)
	}
	defer tcpServer.Close()

	conn, err := net.Dial("tcp", dest.NetAddr())
	if err != nil {
		t.Fatal("failed to dial a TCP connection: ", err)
	}
	defer conn.Close()

	{
		writer := NewWriter(conn)
		if _, ok := writer.(*BufferToBytesWriter); !ok {
			t.Fatal("writer is not a BufferToBytesWriter")
		}

		writer2 := NewWriter(writer.(io.Writer))
		if writer2 != writer {
			t.Fatal("writer is not reused")
		}
	}

	tlsConn := tls.Client(conn, &tls.Config{
		InsecureSkipVerify: true,
	})
	defer tlsConn.Close()

	{
		writer := NewWriter(tlsConn)
		if _, ok := writer.(*SequentialWriter); !ok {
			t.Fatal("writer is not a SequentialWriter")
		}
	}
}

type timeoutTestReader struct {
	ch chan MultiBuffer
}

func (r *timeoutTestReader) ReadMultiBuffer() (MultiBuffer, error) {
	mb, ok := <-r.ch
	if !ok {
		return nil, io.EOF
	}
	return mb, nil
}

type immediateTestReader struct{}

func (immediateTestReader) ReadMultiBuffer() (MultiBuffer, error) {
	b := New()
	b.WriteString("data")
	return MultiBuffer{b}, nil
}

type recordingCounter struct {
	atomic.Int64
}

func (c *recordingCounter) Value() int64      { return c.Load() }
func (c *recordingCounter) Set(v int64) int64 { return c.Swap(v) }

func TestTimeoutWrapperReaderTimeoutThenReuse(t *testing.T) {
	inner := &timeoutTestReader{ch: make(chan MultiBuffer)}
	r := &TimeoutWrapperReader{Reader: inner}

	if _, err := r.ReadMultiBufferTimeout(20 * time.Millisecond); err != ErrReadTimeout {
		t.Fatalf("expected ErrReadTimeout, got %v", err)
	}

	// The read pending from the timed-out call must survive and be reused.
	payload := New()
	payload.WriteString("pending")
	inner.ch <- MultiBuffer{payload}

	mb, err := r.ReadMultiBufferTimeout(time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := string(mb[0].Bytes()); got != "pending" {
		t.Fatalf("unexpected payload %q", got)
	}
	ReleaseMulti(mb)
}

func TestTimeoutWrapperReaderCounter(t *testing.T) {
	counter := &recordingCounter{}
	r := &TimeoutWrapperReader{Reader: immediateTestReader{}, Counter: counter}

	mb, err := r.ReadMultiBuffer()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if counter.Value() != int64(mb.Len()) {
		t.Fatalf("counter = %d, want %d", counter.Value(), mb.Len())
	}
	ReleaseMulti(mb)

	mb, err = r.ReadMultiBufferTimeout(time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if counter.Value() != int64(2*mb.Len()) {
		t.Fatalf("counter = %d, want %d", counter.Value(), 2*mb.Len())
	}
	ReleaseMulti(mb)
}

// TestTimeoutWrapperReaderNoSleepPileup guards against timeout goroutines that
// sleep to completion instead of being cancelled: a successful read must not
// leave one sleeping goroutine per call behind.
func TestTimeoutWrapperReaderNoSleepPileup(t *testing.T) {
	before := runtime.NumGoroutine()
	r := &TimeoutWrapperReader{Reader: immediateTestReader{}}
	const iterations = 300
	for i := 0; i < iterations; i++ {
		mb, err := r.ReadMultiBufferTimeout(200 * time.Millisecond)
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		ReleaseMulti(mb)
	}
	// Let any legitimately pending worker drain.
	time.Sleep(50 * time.Millisecond)
	if growth := runtime.NumGoroutine() - before; growth > 20 {
		t.Fatalf("goroutine growth %d > 20: timeout path leaks sleeping goroutines", growth)
	}
}

func BenchmarkTimeoutWrapperReaderRead(b *testing.B) {
	r := &TimeoutWrapperReader{Reader: immediateTestReader{}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mb, err := r.ReadMultiBufferTimeout(10 * time.Millisecond)
		if err != nil {
			b.Fatal(err)
		}
		ReleaseMulti(mb)
	}
}

func BenchmarkTimeoutWrapperReaderPlainRead(b *testing.B) {
	r := &TimeoutWrapperReader{Reader: immediateTestReader{}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mb, err := r.ReadMultiBuffer()
		if err != nil {
			b.Fatal(err)
		}
		ReleaseMulti(mb)
	}
}
