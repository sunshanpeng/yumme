package security

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/tink-crypto/tink-go/v2/daead/subtle"
)

const (
	workspaceDataKeySize          = 32
	workspaceDataKeyIdentityFmt   = "workspace-data-key/v1/%s"
	instanceDataKeyIdentityFmt    = "instance-data-key/v1/%s"
	workspaceFieldAADPrefix       = "yumme/workspace-field/v3/"
	workspaceFieldIndexHKDFLabel  = "yumme/workspace-field-index/v1"
	workspaceFieldSIVHKDFLabel    = "yumme/workspace-field/aes-siv/v3"
	workspaceFieldIndexHMACFormat = "%d:%s%s"

	// instanceDataKeyHKDFLabelPrefix is the HKDF info prefix for deriving
	// instance-level data keys; the purpose is appended so different purposes
	// yield independent keys from the same master key.
	instanceDataKeyHKDFLabelPrefix = "yumme/instance-data-key/v1/"
)

// GenerateWorkspaceDataKey 生成工作空间数据密钥。失败必须向上传递，不能降级为零值。
func GenerateWorkspaceDataKey() ([]byte, error) { return generateDataKey() }

// GenerateInstanceDataKey 生成实例级数据密钥，用于不属于任何工作空间的数据（如账号联系方式）。
// 与工作空间数据密钥同样是独立的 32 字节随机值，区别只在密钥的归属与封装身份。
func GenerateInstanceDataKey() ([]byte, error) { return generateDataKey() }

func generateDataKey() ([]byte, error) {
	key := make([]byte, workspaceDataKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// WrapWorkspaceDataKey 用主密钥加密数据密钥，并把密文绑定到工作空间身份。
func (b *SecretBox) WrapWorkspaceDataKey(workspaceID string, dataKey []byte) (string, error) {
	identity, err := workspaceDataKeyIdentity(workspaceID)
	if err != nil {
		return "", err
	}
	if len(dataKey) != workspaceDataKeySize {
		return "", errors.New("工作空间数据密钥长度无效")
	}
	encrypted, err := b.Encrypt(dataKey, identity)
	if err != nil {
		return "", err
	}
	return encodeFieldEnvelope(fieldEnvelopePrefix, encrypted), nil
}

// UnwrapWorkspaceDataKey 按工作空间身份还原数据密钥。
func (b *SecretBox) UnwrapWorkspaceDataKey(workspaceID, wrapped string) ([]byte, error) {
	identity, err := workspaceDataKeyIdentity(workspaceID)
	if err != nil {
		return nil, err
	}
	encrypted, err := decodeFieldEnvelope(fieldEnvelopePrefix, wrapped)
	if err != nil {
		return nil, err
	}
	return b.Decrypt(encrypted, identity)
}

func workspaceDataKeyIdentity(workspaceID string) (string, error) {
	if workspaceID == "" {
		return "", errors.New("工作空间身份无效")
	}
	return fmt.Sprintf(workspaceDataKeyIdentityFmt, workspaceID), nil
}

// WrapInstanceDataKey 用主密钥加密实例级数据密钥，并把密文绑定到用途。
// 封装身份与工作空间数据密钥不同，两类密文不能互相冒充。
func (b *SecretBox) WrapInstanceDataKey(purpose string, dataKey []byte) (string, error) {
	identity, err := instanceDataKeyIdentity(purpose)
	if err != nil {
		return "", err
	}
	if len(dataKey) != workspaceDataKeySize {
		return "", errors.New("实例数据密钥长度无效")
	}
	encrypted, err := b.Encrypt(dataKey, identity)
	if err != nil {
		return "", err
	}
	return encodeFieldEnvelope(fieldEnvelopePrefix, encrypted), nil
}

// UnwrapInstanceDataKey 按用途还原实例级数据密钥。
func (b *SecretBox) UnwrapInstanceDataKey(purpose, wrapped string) ([]byte, error) {
	identity, err := instanceDataKeyIdentity(purpose)
	if err != nil {
		return nil, err
	}
	encrypted, err := decodeFieldEnvelope(fieldEnvelopePrefix, wrapped)
	if err != nil {
		return nil, err
	}
	return b.Decrypt(encrypted, identity)
}

func instanceDataKeyIdentity(purpose string) (string, error) {
	if purpose == "" {
		return "", errors.New("实例数据密钥用途无效")
	}
	return fmt.Sprintf(instanceDataKeyIdentityFmt, purpose), nil
}

// DeriveInstanceDataKey deterministically derives a 32-byte instance-level data key
// from the master key via HKDF-SHA256 for the given purpose (e.g. "accounts").
// Identical inputs always produce identical keys, so the key can be re-derived on
// demand instead of being persisted; different purposes or master keys yield
// independent keys. The returned key is usable directly with NewWorkspaceCipher.
func (b *SecretBox) DeriveInstanceDataKey(purpose string) ([]byte, error) {
	if _, err := instanceDataKeyIdentity(purpose); err != nil {
		return nil, err
	}
	if b == nil || len(b.masterKey) != secretKeySize {
		return nil, errors.New("secret box master key is invalid")
	}
	return hkdf.Key(sha256.New, b.masterKey, nil, instanceDataKeyHKDFLabelPrefix+purpose, workspaceDataKeySize)
}

// WorkspaceCipher 持有单个工作空间的数据密钥，派生字段加密与等值索引子密钥。
// 不同工作空间使用不同密钥，密文无法跨空间替换或关联。
type WorkspaceCipher struct {
	siv      *subtle.AESSIV
	indexKey []byte
}

// NewWorkspaceCipher 接收 32 字节数据密钥，HKDF 派生独立的 AES-SIV 与 HMAC 子密钥。
func NewWorkspaceCipher(dataKey []byte) (*WorkspaceCipher, error) {
	if len(dataKey) != workspaceDataKeySize {
		return nil, errors.New("工作空间数据密钥长度无效")
	}
	sivKey, err := hkdf.Key(sha256.New, dataKey, nil, workspaceFieldSIVHKDFLabel, subtle.AESSIVKeySize)
	if err != nil {
		return nil, err
	}
	siv, err := subtle.NewAESSIV(sivKey)
	if err != nil {
		return nil, err
	}
	indexKey, err := hkdf.Key(sha256.New, dataKey, nil, workspaceFieldIndexHKDFLabel, 32)
	if err != nil {
		return nil, err
	}
	return &WorkspaceCipher{siv: siv, indexKey: indexKey}, nil
}

// EncryptField 为同一列生成可直接等值匹配的密文，AAD 只绑定列名。
func (c *WorkspaceCipher) EncryptField(plaintext []byte, column string) (string, error) {
	aad, err := c.workspaceFieldAAD(column)
	if err != nil {
		return "", err
	}
	encrypted, err := c.siv.EncryptDeterministically(plaintext, aad)
	if err != nil {
		return "", err
	}
	return encodeFieldEnvelope(searchableFieldEnvelopePrefix, encrypted), nil
}

// DecryptField 使用加密时的列名还原字段值。
func (c *WorkspaceCipher) DecryptField(value, column string) ([]byte, error) {
	aad, err := c.workspaceFieldAAD(column)
	if err != nil {
		return nil, err
	}
	encrypted, err := decodeFieldEnvelope(searchableFieldEnvelopePrefix, value)
	if err != nil {
		return nil, err
	}
	return c.siv.DecryptDeterministically(encrypted, aad)
}

// FieldIndex 返回等值查询所需的固定长度摘要。column 必须在写入与查询时相同。
func (c *WorkspaceCipher) FieldIndex(column, value string) (string, error) {
	if c == nil || len(c.indexKey) == 0 || column == "" {
		return "", errors.New("字段索引配置或列名无效")
	}
	mac := hmac.New(sha256.New, c.indexKey)
	// 长度前缀区分列名与原值的边界，最后一段是完整原值。
	_, _ = fmt.Fprintf(mac, workspaceFieldIndexHMACFormat, len(column), column, value)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (c *WorkspaceCipher) workspaceFieldAAD(column string) ([]byte, error) {
	if c == nil || c.siv == nil || column == "" {
		return nil, errors.New("工作空间字段加密配置或列名无效")
	}
	// 长度前缀消除列名拼接歧义。
	return fmt.Appendf(nil, "%s%d:%s", workspaceFieldAADPrefix, len(column), column), nil
}
