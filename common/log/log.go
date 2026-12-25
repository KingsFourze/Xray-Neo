package log // import "github.com/xtls/xray-core/common/log"

import (
	"sync/atomic"

	"github.com/xtls/xray-core/common/serial"
)

// Message is the interface for all log messages.
type Message interface {
	String() string
}

// Handler is the interface for log handler.
type Handler interface {
	Handle(msg Message)
}

// GeneralMessage is a general log message that can contain all kind of content.
type GeneralMessage struct {
	Severity Severity
	Content  interface{}
}

// String implements Message.
func (m *GeneralMessage) String() string {
	return serial.Concat("[", m.Severity, "] ", m.Content)
}

// Record writes a message into log stream.
func Record(msg Message) {
	if h := logHandler.Load(); h != nil {
		(*h).Handle(msg)
	}
}

type accessController interface {
	AccessEnabled() bool
	DNSEnabled() bool
}

// AccessEnabled reports whether access logs are being recorded.
func AccessEnabled() bool {
	h := logHandler.Load()
	if h == nil {
		return false
	}
	if ac, ok := (*h).(accessController); ok {
		return ac.AccessEnabled()
	}
	return true
}

// DNSEnabled reports whether DNS logs are being recorded.
func DNSEnabled() bool {
	h := logHandler.Load()
	if h == nil {
		return false
	}
	if ac, ok := (*h).(accessController); ok {
		return ac.DNSEnabled()
	}
	return true
}

type SeverityLogger interface {
	Handler
	Severity() Severity
}

func GetSeverity() Severity {
	if h := logHandler.Load(); h != nil {
		if sh, ok := (*h).(SeverityLogger); ok {
			return sh.Severity()
		}
	}
	// log everything by default
	return Severity_Debug
}

// Enabled reports whether a message with the given severity would be recorded.
func Enabled(severity Severity) bool {
	return GetSeverity() >= severity
}

var logHandler atomic.Pointer[Handler]

// RegisterHandler registers a new handler as current log handler. Previous registered handler will be discarded.
func RegisterHandler(handler Handler) {
	if handler == nil {
		panic("Log handler is nil")
	}
	logHandler.Store(&handler)
}
