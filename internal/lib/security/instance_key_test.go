package security

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func newInstanceTestBox(t *testing.T, seed byte) *SecretBox {
	t.Helper()
	box, err := NewSecretBox(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{seed}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func TestInstanceDataKeyWrapRoundTrip(t *testing.T) {
	box := newInstanceTestBox(t, 5)
	dataKey, err := GenerateInstanceDataKey()
	if err != nil || len(dataKey) != 32 {
		t.Fatalf("生成实例数据密钥: %v 长度 %d", err, len(dataKey))
	}
	other, err := GenerateInstanceDataKey()
	if err != nil || bytes.Equal(dataKey, other) {
		t.Fatal("每次生成的实例数据密钥必须相互独立")
	}
	wrapped, err := box.WrapInstanceDataKey("accounts", dataKey)
	if err != nil {
		t.Fatal(err)
	}
	// 与工作空间数据密钥同一封装格式：ENC(v1.…)，12 字节 nonce + 32 字节密钥 + 16 字节标签。
	if !strings.HasPrefix(wrapped, "ENC(v1.") || !strings.HasSuffix(wrapped, ")") || len(wrapped) != 88 {
		t.Fatalf("封装格式不符: %q", wrapped)
	}
	again, err := box.WrapInstanceDataKey("accounts", dataKey)
	if err != nil || again == wrapped {
		t.Fatal("封装使用随机 nonce，同一密钥两次封装必须不同")
	}
	for _, value := range []string{wrapped, again} {
		got, err := box.UnwrapInstanceDataKey("accounts", value)
		if err != nil || !bytes.Equal(got, dataKey) {
			t.Fatalf("解封失败: %v", err)
		}
	}
}

func TestInstanceDataKeyWrapRejectsOtherPurposeKindAndMasterKey(t *testing.T) {
	box := newInstanceTestBox(t, 5)
	dataKey, err := GenerateInstanceDataKey()
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := box.WrapInstanceDataKey("accounts", dataKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := box.UnwrapInstanceDataKey("other", wrapped); err == nil {
		t.Fatal("换一个用途解封必须失败")
	}
	if _, err := newInstanceTestBox(t, 6).UnwrapInstanceDataKey("accounts", wrapped); err == nil {
		t.Fatal("换一把主密钥解封必须失败")
	}
	// 工作空间与实例两类封装身份不同：即使标识字符串相同，也不能互相冒充。
	workspaceWrapped, err := box.WrapWorkspaceDataKey("accounts", dataKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := box.UnwrapInstanceDataKey("accounts", workspaceWrapped); err == nil {
		t.Fatal("工作空间数据密钥的封装不能当作实例数据密钥解封")
	}
	if _, err := box.UnwrapWorkspaceDataKey("accounts", wrapped); err == nil {
		t.Fatal("实例数据密钥的封装不能当作工作空间数据密钥解封")
	}
}

func TestInstanceDataKeyWrapRejectsInvalidInput(t *testing.T) {
	box := newInstanceTestBox(t, 5)
	dataKey, err := GenerateInstanceDataKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := box.WrapInstanceDataKey("", dataKey); err == nil {
		t.Fatal("用途为空必须拒绝")
	}
	if _, err := box.WrapInstanceDataKey("accounts", dataKey[:16]); err == nil {
		t.Fatal("密钥长度不是 32 字节必须拒绝")
	}
	if _, err := box.UnwrapInstanceDataKey("", "ENC(v1.AAAA)"); err == nil {
		t.Fatal("用途为空的解封必须拒绝")
	}
	for _, value := range []string{"", "not-an-envelope", "ENC(v2.AAAA)", "ENC(v1.***)"} {
		if _, err := box.UnwrapInstanceDataKey("accounts", value); err == nil {
			t.Fatalf("格式无效的封装必须拒绝: %q", value)
		}
	}
}

// 实例数据密钥派生的字段加密器与工作空间的使用同一套 AES-SIV：同一列同一原值得到同一密文，
// 不同数据密钥互不相通。
func TestInstanceDataKeyDerivesDeterministicFieldCipher(t *testing.T) {
	first, err := GenerateInstanceDataKey()
	if err != nil {
		t.Fatal(err)
	}
	second, err := GenerateInstanceDataKey()
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewWorkspaceCipher(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewWorkspaceCipher(second)
	if err != nil {
		t.Fatal(err)
	}
	one, err := a.EncryptField([]byte("person@example.invalid"), "email")
	if err != nil {
		t.Fatal(err)
	}
	two, err := a.EncryptField([]byte("person@example.invalid"), "email")
	if err != nil || one != two {
		t.Fatal("同一数据密钥、列和原值必须得到同一密文")
	}
	if other, err := b.EncryptField([]byte("person@example.invalid"), "email"); err != nil || other == one {
		t.Fatal("不同数据密钥必须得到不同密文")
	}
	if _, err := b.DecryptField(one, "email"); err == nil {
		t.Fatal("别的数据密钥必须解密失败")
	}
	if got, err := a.DecryptField(one, "email"); err != nil || string(got) != "person@example.invalid" {
		t.Fatalf("解密失败: %v", err)
	}
}
