package observability

import (
	"math"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.uber.org/zap"
)

const maxLogObjectDepth = 16

// LogFields 嵌入日志专用结构体，允许其未标记字段作为普通日志值编码。
type LogFields struct{}

func (LogFields) logPayload() {}

// LogPayload 由嵌入 LogFields 的日志结构体实现。
type LogPayload interface{ logPayload() }

// LogFieldEncrypter 由持有密钥的调用进程提供，例如控制面的 SecretBox。
type LogFieldEncrypter interface {
	EncryptField(plaintext []byte, identity string) (string, error)
}

type searchableLogFieldEncrypter interface {
	EncryptSearchableLogField(plaintext []byte, field string) (string, error)
}

// LogObject 先生成安全字段快照，再交给 JSON 和 OTLP 编码器。
// encrypt 加密字符串或字节切片，plain 是默认规则，- 省略字段。
// encrypt_siv 使用字段名作为等值匹配身份，同一字段名和字段值产生相同密文。
// event 和 key 是调用点定义的日志事件名和对象字段名。
func LogObject(encrypter LogFieldEncrypter, event, key string, value LogPayload) zap.Field {
	object := logIndirect(reflect.ValueOf(value))
	if event == "" || key == "" || !utf8.ValidString(event) || !utf8.ValidString(key) || object.Kind() != reflect.Struct {
		return zap.Skip()
	}
	path := "log/" + url.PathEscape(event) + "/" + url.PathEscape(key)
	fields := projectLogFields(encrypter, path, object, maxLogObjectDepth)
	if len(fields) == 0 {
		return zap.Skip()
	}
	return zap.Reflect(key, fields)
}

func projectLogFields(encrypter LogFieldEncrypter, path string, object reflect.Value, depth int) map[string]any {
	marker, ok := object.Type().FieldByName("LogFields")
	if !ok || !marker.Anonymous || (marker.Type != reflect.TypeFor[LogFields]() && marker.Type != reflect.TypeFor[*LogFields]()) {
		return nil
	}
	fields := make(map[string]any)
	names := make(map[string]bool)
	for i := range object.NumField() {
		field := object.Type().Field(i)
		rule := field.Tag.Get("log")
		if !field.IsExported() || (rule != "" && rule != "plain" && rule != "encrypt" && rule != "encrypt_siv") {
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" || !utf8.ValidString(name) {
			continue
		}
		if name == "" {
			name = field.Name
		}
		if names[name] {
			// 同名字段存在歧义，省略该键，避免明文字段覆盖密文。
			delete(fields, name)
			continue
		}
		names[name] = true
		value := projectLogValue(encrypter, path+"/"+url.PathEscape(name), name, object.Field(i), rule, depth-1)
		if value != nil {
			fields[name] = value
		}
	}
	return fields
}

func projectLogValue(encrypter LogFieldEncrypter, path, field string, value reflect.Value, rule string, depth int) any {
	if depth <= 0 {
		return nil
	}
	value = logIndirect(value)
	if rule == "encrypt" || rule == "encrypt_siv" {
		if encrypter == nil {
			return nil
		}
		var plain []byte
		switch {
		case value.Kind() == reflect.String:
			plain = []byte(value.String())
		case value.Kind() == reflect.Slice && value.Type().Elem().Kind() == reflect.Uint8 && !value.IsNil():
			plain = value.Bytes()
		default:
			return nil
		}
		var ciphertext string
		var err error
		if rule == "encrypt_siv" {
			searchable, ok := encrypter.(searchableLogFieldEncrypter)
			if !ok || field == "" {
				return nil
			}
			// 等值匹配身份只取字段名，跨事件、跨日志来源可关联。
			ciphertext, err = searchable.EncryptSearchableLogField(plain, field)
		} else {
			ciphertext, err = encrypter.EncryptField(plain, path)
		}
		if err != nil {
			return nil
		}
		return ciphertext
	}

	switch value.Kind() {
	case reflect.Struct:
		if fields := projectLogFields(encrypter, path, value, depth); len(fields) > 0 {
			return fields
		}
	case reflect.Array, reflect.Slice:
		if value.Type().Elem().Kind() == reflect.Uint8 || (value.Kind() == reflect.Slice && value.IsNil()) {
			return nil
		}
		items := make([]any, 0, value.Len())
		for i := range value.Len() {
			// encrypt 身份按实际写入日志的下标编码，省略元素后仍可从日志重建身份。
			if item := projectLogValue(encrypter, path+"/"+strconv.Itoa(len(items)), field, value.Index(i), rule, depth-1); item != nil {
				items = append(items, item)
			}
		}
		return items
	case reflect.String:
		return strings.ToValidUTF8(value.String(), "\uFFFD")
	case reflect.Bool:
		return value.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return value.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		number := value.Uint()
		if number > math.MaxInt64 {
			return strconv.FormatUint(number, 10)
		}
		return number
	case reflect.Float32, reflect.Float64:
		if number := value.Float(); !math.IsNaN(number) && !math.IsInf(number, 0) {
			return number
		}
	}
	return nil
}

func logIndirect(value reflect.Value) reflect.Value {
	for depth := 0; value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface; depth++ {
		if value.IsNil() || depth >= maxLogObjectDepth {
			return reflect.Value{}
		}
		value = value.Elem()
	}
	return value
}
