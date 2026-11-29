package security

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestEncryptedFieldEnvelope(t *testing.T) {
	box, err := NewSecretBox(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	value, err := box.EncryptField([]byte("敏感字段"), "record/a")
	if err != nil || !strings.HasPrefix(value, "ENC(v1.master.") || !strings.HasSuffix(value, ")") {
		t.Fatalf("密文格式错误: %v", err)
	}
	other, err := box.EncryptField([]byte("敏感字段"), "record/a")
	if err != nil || other == value {
		t.Fatalf("每次写入必须随机加密: %v", err)
	}
	plain, err := box.DecryptField(value, "record/a")
	if err != nil || string(plain) != "敏感字段" {
		t.Fatalf("密文不能往返: %v", err)
	}
	if _, err := box.DecryptField(value, "record/b"); err == nil {
		t.Fatal("可以跨记录解密")
	}
	for _, bad := range []string{"明文", "ENC(v1.master.*)", strings.Replace(value, "v1.", "v2.", 1), strings.Replace(value, ".master.", ".other.", 1)} {
		if _, err := box.DecryptField(bad, "record/a"); err == nil {
			t.Fatal("接受了无效格式或未知密钥")
		}
	}
}

func TestFieldIndexIsFixedLengthAndScoped(t *testing.T) {
	box, err := NewSecretBox(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	index, err := box.FieldIndex("accounts.identifier", "workspace-a", "匹配值")
	if err != nil || len(index) != 64 {
		t.Fatalf("索引长度=%d，错误=%v", len(index), err)
	}
	repeated, err := box.FieldIndex("accounts.identifier", "workspace-a", "匹配值")
	if err != nil || repeated != index {
		t.Fatalf("同一作用域中的等值索引必须稳定: %v", err)
	}
	for _, change := range [][3]string{
		{"accounts.identifier", "workspace-b", "匹配值"},
		{"accounts.other", "workspace-a", "匹配值"},
		{"accounts.identifier", "workspace-a", "另一匹配值"},
	} {
		other, err := box.FieldIndex(change[0], change[1], change[2])
		if err != nil || len(other) != 64 || other == index {
			t.Fatalf("不同字段、作用域或值必须隔离: %v", err)
		}
	}
}
