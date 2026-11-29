package observability_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sunshanpeng/yummy/internal/lib/observability"
	"github.com/sunshanpeng/yummy/internal/lib/security"
	"go.opentelemetry.io/contrib/bridges/otelzap"
	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestLogObjectProtectsFieldsInJSONAndOTLP(t *testing.T) {
	box, err := security.NewSecretBox(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	captured := &logCapture{}
	provider := sdklog.NewLoggerProvider(sdklog.WithProcessor(captured))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	logger := zap.New(zapcore.NewTee(
		zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&output), zap.InfoLevel),
		otelzap.NewCore("test", otelzap.WithLoggerProvider(provider)),
	))
	type contact struct {
		observability.LogFields
		Email    string `json:"email" log:"encrypt"`
		Password string `json:"password" log:"-"`
		Token    string `json:"token" log:"-"`
	}
	type interfaceOnly struct {
		observability.LogPayload
		Status string `json:"status"`
	}
	const email, password, token, payload = "fixture@example.invalid", "synthetic-pass", "synthetic-token", "private-fixture-bytes"
	request := struct {
		observability.LogFields
		Status   string        `json:"status"`
		Sequence uint64        `json:"sequence"`
		Contacts []*contact    `json:"contacts"`
		Payload  []byte        `json:"payload" log:"encrypt"`
		Unmarked interfaceOnly `json:"unmarked"`
	}{Status: "a\xffb", Sequence: ^uint64(0), Contacts: []*contact{nil, {Email: email, Password: password, Token: token}}, Payload: []byte(payload), Unmarked: interfaceOnly{Status: "not-opted-in"}}
	field := observability.LogObject(box, "account.updated", "request", &request)
	request.Contacts[1].Email = "new-value-must-not-be-logged"
	logger.Info("账号更新", field)

	var entry struct {
		Request struct {
			Status   string              `json:"status"`
			Sequence json.RawMessage     `json:"sequence"`
			Contacts []map[string]string `json:"contacts"`
			Payload  string              `json:"payload"`
		} `json:"request"`
	}
	if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Request.Status != "a�b" || len(entry.Request.Contacts) != 1 || len(entry.Request.Contacts[0]) != 1 {
		t.Fatal("状态和明确标记的联系人字段应保留")
	}
	encryptedEmail := entry.Request.Contacts[0]["email"]
	for _, check := range []struct{ encrypted, identity, plaintext string }{
		{encryptedEmail, "log/account.updated/request/contacts/0/email", email},
		{entry.Request.Payload, "log/account.updated/request/payload", payload},
	} {
		clear, err := box.DecryptField(check.encrypted, check.identity)
		if err != nil || string(clear) != check.plaintext {
			t.Fatalf("应输出可按日志身份解密的 ENC 密文: %v", err)
		}
	}
	otlpRequest := logAttribute(captured.attributes, "request")
	if status := logAttribute(otlpRequest.AsMap(), "status").AsString(); status != entry.Request.Status {
		t.Error("两路日志应使用相同的有效 UTF-8")
	}
	if sequence := logAttribute(otlpRequest.AsMap(), "sequence").AsString(); string(entry.Request.Sequence) != `"18446744073709551615"` || sequence != "18446744073709551615" {
		t.Error("超过 int64 的无符号数应在两路日志中保留为十进制字符串")
	}
	otlpContacts := logAttribute(otlpRequest.AsMap(), "contacts").AsSlice()
	if len(otlpContacts) != 1 || logAttribute(otlpContacts[0].AsMap(), "email").AsString() != encryptedEmail ||
		logAttribute(otlpRequest.AsMap(), "payload").AsString() != entry.Request.Payload {
		t.Fatal("JSON 和 OTLP 应输出同一份字段密文")
	}
	for _, plaintext := range []string{email, password, token, payload, "new-value-must-not-be-logged", "not-opted-in"} {
		if strings.Contains(output.String(), plaintext) || strings.Contains(otlpRequest.Emit(), plaintext) {
			t.Fatal("原始敏感值进入日志")
		}
	}
}

func TestLogObjectOmitsFieldsWithoutSafeEncoding(t *testing.T) {
	var output bytes.Buffer
	logger := zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&output), zap.InfoLevel))
	type rawRequest struct{ Token string }
	entry := struct {
		observability.LogFields
		Status    string            `json:"status"`
		Sensitive string            `json:"sensitive" log:"encrypt"`
		Auth      map[string]string `json:"headers"`
		Hidden    string            `json:"-" log:"plain"`
		Invalid   string            `json:"invalid" log:"encrpyt"`
		Raw       rawRequest        `json:"raw"`
	}{
		Status: "failed", Sensitive: "sensitive-fixture", Hidden: "hidden-fixture", Invalid: "invalid-tag-fixture",
		Auth: map[string]string{"Authorization": "header-fixture"}, Raw: rawRequest{Token: "raw-token-fixture"},
	}
	logger.Info("结果", observability.LogObject(nil, "test.failed", "request", entry))
	var result struct {
		Request map[string]string `json:"request"`
	}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Request) != 1 || result.Request["status"] != "failed" {
		t.Fatal("缺少主密钥时仍须保留排障信息，并省略无法按日志规则安全编码的字段")
	}
}

type logCapture struct {
	attributes []attribute.KeyValue
}

func (*logCapture) Enabled(context.Context, sdklog.EnabledParameters) bool { return true }
func (*logCapture) Shutdown(context.Context) error                         { return nil }
func (*logCapture) ForceFlush(context.Context) error                       { return nil }

func (p *logCapture) OnEmit(_ context.Context, record *sdklog.Record) error {
	record.WalkAttributes(func(kv attribute.KeyValue) bool {
		p.attributes = append(p.attributes, kv)
		return true
	})
	return nil
}

func logAttribute(attributes []attribute.KeyValue, key attribute.Key) attribute.Value {
	for _, value := range attributes {
		if value.Key == key {
			return value.Value
		}
	}
	return attribute.Value{}
}
