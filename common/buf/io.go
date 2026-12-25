package buf

import (
	"context"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/xtls/xray-core/app/stats"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/transport/internet/stat"
)

// Reader extends io.Reader with MultiBuffer.
type Reader interface {
	// ReadMultiBuffer reads content from underlying reader, and put it into a MultiBuffer.
	ReadMultiBuffer() (MultiBuffer, error)
}

// ErrReadTimeout is an error that happens with IO timeout.
var ErrReadTimeout = errors.New("IO timeout")

// TimeoutReader is a reader that returns error if Read() operation takes longer than the given timeout.
type TimeoutReader interface {
	Reader
	ReadMultiBufferTimeout(time.Duration) (MultiBuffer, error)
}

// HeldBuffer is a reader that may already own bytes taken from the underlying connection.
type HeldBuffer interface {
	HeldBytes() int32
}

// UnwrapReader exposes the next reader in a wrapper chain.
type UnwrapReader interface {
	UnwrapReader() Reader
}

type TimeoutWrapperReader struct {
	Reader
	stats.Counter
	sync.Mutex
	mb   MultiBuffer
	err  error
	done chan struct{}
}

func (r *TimeoutWrapperReader) HeldBytes() int32 {
	r.Lock()
	defer r.Unlock()
	if r.done != nil {
		return 1
	}
	return r.mb.Len()
}

func (r *TimeoutWrapperReader) UnwrapReader() Reader {
	return r.Reader
}

func (r *TimeoutWrapperReader) takeBufferedLocked() (MultiBuffer, error) {
	mb, err := r.mb, r.err
	r.mb, r.err = nil, nil
	if r.Counter != nil {
		r.Counter.Add(int64(mb.Len()))
	}
	return mb, err
}

func (r *TimeoutWrapperReader) ReadMultiBuffer() (MultiBuffer, error) {
	r.Lock()
	done := r.done
	r.Unlock()
	if done != nil {
		<-done
		r.Lock()
		r.done = nil
		mb, err := r.takeBufferedLocked()
		r.Unlock()
		return mb, err
	}
	mb, err := r.Reader.ReadMultiBuffer()
	if r.Counter != nil {
		r.Counter.Add(int64(mb.Len()))
	}
	return mb, err
}

func (r *TimeoutWrapperReader) ReadMultiBufferTimeout(duration time.Duration) (MultiBuffer, error) {
	r.Lock()
	if r.done == nil {
		r.done = make(chan struct{})
		done := r.done
		r.Unlock()
		go func() {
			mb, err := r.Reader.ReadMultiBuffer()
			r.Lock()
			r.mb, r.err = mb, err
			r.Unlock()
			close(done)
		}()
	} else {
		r.Unlock()
	}
	r.Lock()
	done := r.done
	r.Unlock()
	// Stop the timer as soon as the read completes so a long timeout does not
	// leave it pending.
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-done:
		r.Lock()
		r.done = nil
		mb, err := r.takeBufferedLocked()
		r.Unlock()
		return mb, err
	case <-timer.C:
		return nil, ErrReadTimeout
	}
}

// Writer extends io.Writer with MultiBuffer.
type Writer interface {
	// WriteMultiBuffer writes a MultiBuffer into underlying writer.
	WriteMultiBuffer(MultiBuffer) error
}

// WriteAllBytes ensures all bytes are written into the given writer.
func WriteAllBytes(writer io.Writer, payload []byte, c stats.Counter) error {
	wc := 0
	defer func() {
		if c != nil {
			c.Add(int64(wc))
		}
	}()

	for len(payload) > 0 {
		n, err := writer.Write(payload)
		wc += n
		if err != nil {
			return err
		}
		payload = payload[n:]
	}
	return nil
}

func isPacketReader(reader io.Reader) bool {
	_, ok := reader.(net.PacketConn)
	return ok
}

// NewReader creates a new Reader.
// The Reader instance doesn't take the ownership of reader.
func NewReader(reader io.Reader) Reader {
	if mr, ok := reader.(Reader); ok {
		return mr
	}

	if isPacketReader(reader) {
		return &PacketReader{
			Reader: reader,
		}
	}

	_, isFile := reader.(*os.File)
	if !isFile && useReadV() {
		if sc, ok := reader.(syscall.Conn); ok {
			rawConn, err := sc.SyscallConn()
			if err != nil {
				if errors.InfoEnabled() {
					errors.LogInfoInner(context.Background(), err, "failed to get sysconn")
				}
			} else {
				var counter stats.Counter

				if statConn, ok := reader.(*stat.CounterConnection); ok {
					reader = statConn.Connection
					counter = statConn.ReadCounter
				}
				return NewReadVReader(reader, rawConn, counter)
			}
		}
	}

	return &SingleReader{
		Reader: reader,
	}
}

// NewPacketReader creates a new PacketReader based on the given reader.
func NewPacketReader(reader io.Reader) Reader {
	if mr, ok := reader.(Reader); ok {
		return mr
	}

	return &PacketReader{
		Reader: reader,
	}
}

func isPacketWriter(writer io.Writer) bool {
	if _, ok := writer.(net.PacketConn); ok {
		return true
	}

	// If the writer doesn't implement syscall.Conn, it is probably not a TCP connection.
	if _, ok := writer.(syscall.Conn); !ok {
		return true
	}
	return false
}

// NewWriter creates a new Writer.
func NewWriter(writer io.Writer) Writer {
	if mw, ok := writer.(Writer); ok {
		return mw
	}

	iConn := writer
	if statConn, ok := writer.(*stat.CounterConnection); ok {
		iConn = statConn.Connection
	}

	if isPacketWriter(iConn) {
		return &SequentialWriter{
			Writer: writer,
		}
	}

	var counter stats.Counter

	if statConn, ok := writer.(*stat.CounterConnection); ok {
		counter = statConn.WriteCounter
	}
	return &BufferToBytesWriter{
		Writer:  iConn,
		counter: counter,
	}
}
