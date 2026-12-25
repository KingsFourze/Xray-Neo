package log_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/xtls/xray-core/common/log"
	"github.com/xtls/xray-core/common/net"
)

type testLogger struct {
	value string
}

func (l *testLogger) Handle(msg log.Message) {
	l.value = msg.String()
}

func TestLogRecord(t *testing.T) {
	var logger testLogger
	log.RegisterHandler(&logger)

	ip := "8.8.8.8"
	log.Record(&log.GeneralMessage{
		Severity: log.Severity_Error,
		Content:  net.ParseAddress(ip),
	})

	if diff := cmp.Diff("[Error] "+ip, logger.value); diff != "" {
		t.Error(diff)
	}
}

type severityLogger struct {
	testLogger
	severity log.Severity
}

func (l *severityLogger) Severity() log.Severity {
	return l.severity
}

func TestEnabled(t *testing.T) {
	logger := &severityLogger{severity: log.Severity_Warning}
	log.RegisterHandler(logger)
	t.Cleanup(func() {
		log.RegisterHandler(&testLogger{})
	})

	if !log.Enabled(log.Severity_Error) || !log.Enabled(log.Severity_Warning) {
		t.Fatal("warning level should record warning and error")
	}
	if log.Enabled(log.Severity_Info) || log.Enabled(log.Severity_Debug) {
		t.Fatal("warning level should skip info and debug")
	}
}
