//go:build openbsd

package buf

import (
	"io"
	"syscall"

	"github.com/xtls/xray-core/app/stats"
)

func useReadV() bool {
	return false
}

func NewReadVReader(reader io.Reader, rawConn syscall.RawConn, counter stats.Counter) Reader {
	panic("not implemented")
}

// IsDirectConnReader reports whether reader reads directly from a connection.
func IsDirectConnReader(reader Reader) bool {
	return false
}
