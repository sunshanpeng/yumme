package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const fieldEnvelopePrefix = "ENC(v1.master."

// EncryptField 将随机密文包装为带格式版本和密钥标识的文本。
func (b *SecretBox) EncryptField(plaintext []byte, identity string) (string, error) {
	encrypted, err := b.Encrypt(plaintext, identity)
	if err != nil {
		return "", err
	}
	return fieldEnvelopePrefix + base64.StdEncoding.EncodeToString(encrypted) + ")", nil
}

func (b *SecretBox) DecryptField(value, identity string) ([]byte, error) {
	payload, prefixOK := strings.CutPrefix(value, fieldEnvelopePrefix)
	payload, suffixOK := strings.CutSuffix(payload, ")")
	if !prefixOK || !suffixOK || strings.ContainsAny(payload, "\r\n") {
		return nil, errors.New("字段密文格式或密钥标识无效")
	}
	encrypted, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err != nil {
		return nil, errors.New("字段密文编码无效")
	}
	return b.Decrypt(encrypted, identity)
}

// FieldIndex 返回等值查询所需的固定长度摘要。field 和 scope 必须在写入与查询时相同。
func (b *SecretBox) FieldIndex(field, scope, value string) (string, error) {
	if b == nil || len(b.indexKey) == 0 || field == "" || scope == "" {
		return "", errors.New("字段索引配置或作用域无效")
	}
	mac := hmac.New(sha256.New, b.indexKey)
	// 长度前缀区分字段与作用域的边界，最后一段是完整原值。
	_, _ = fmt.Fprintf(mac, "%d:%s%d:%s%s", len(field), field, len(scope), scope, value)
	return hex.EncodeToString(mac.Sum(nil)), nil
}
