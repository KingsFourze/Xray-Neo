package errors_test

import (
	"io"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	. "github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/log"
)

type severityHandler struct {
	severity log.Severity
}

func (h *severityHandler) Handle(log.Message) {}

func (h *severityHandler) Severity() log.Severity {
	return h.severity
}

func TestLogEnabled(t *testing.T) {
	log.RegisterHandler(&severityHandler{severity: log.Severity_Error})
	t.Cleanup(func() {
		log.RegisterHandler(&severityHandler{severity: log.Severity_Debug})
	})
	if !ErrorEnabled() || WarningEnabled() || InfoEnabled() || DebugEnabled() {
		t.Fatal("error level should enable only error logs")
	}

	hits := 0
	expensive := func() string {
		hits++
		return "addr"
	}
	if InfoEnabled() {
		LogInfo(nil, expensive())
	}
	if hits != 0 {
		t.Fatalf("disabled info log evaluated arguments: hits=%d", hits)
	}
	if ErrorEnabled() {
		LogError(nil, expensive())
	}
	if hits != 1 {
		t.Fatalf("enabled error log skipped arguments: hits=%d", hits)
	}
}

func TestError(t *testing.T) {
	err := New("TestError")
	if v := err.Error(); !strings.Contains(v, "TestError") {
		t.Error("error: ", v)
	}

	err = New("TestError2").Base(io.EOF)
	if v := err.Error(); !strings.Contains(v, "EOF") {
		t.Error("error: ", v)
	}

	err = New("TestError3").Base(io.EOF)
	err = New("TestError4").Base(err)
	if v := err.Error(); !strings.Contains(v, "EOF") {
		t.Error("error: ", v)
	}
}

func TestErrorMessage(t *testing.T) {
	data := []struct {
		err error
		msg string
	}{
		{
			err: New("a").Base(New("b")),
			msg: "common/errors_test: a > common/errors_test: b",
		},
	}

	for _, d := range data {
		if diff := cmp.Diff(d.msg, d.err.Error()); diff != "" {
			t.Error(diff)
		}
	}
}
