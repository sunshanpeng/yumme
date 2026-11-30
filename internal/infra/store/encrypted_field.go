package store

import (
	"context"
	"errors"
	"reflect"

	"github.com/sunshanpeng/yumme/internal/lib/security"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

type fieldEncryptionKey struct{}

// EncryptedFieldIdentity 由加密模型的值接收者实现。身份必须绑定列和资源，缺少身份列时返回空串。
type EncryptedFieldIdentity interface {
	EncryptionIdentity(column string) string
}

// WithFieldEncryption 保留原事务和请求上下文，为标记 serializer:encrypted 的字段注入加密器。
func WithFieldEncryption(tx *gorm.DB, box *security.SecretBox) *gorm.DB {
	return tx.WithContext(context.WithValue(tx.Statement.Context, fieldEncryptionKey{}, box))
}

type encryptedSerializer struct{}

func init() { schema.RegisterSerializer("encrypted", encryptedSerializer{}) }

func encryptedFieldContext(ctx context.Context, field *schema.Field, record reflect.Value) (*security.SecretBox, string, error) {
	box, _ := ctx.Value(fieldEncryptionKey{}).(*security.SecretBox)
	if !record.CanInterface() {
		return nil, "", errors.New("缺少加密字段的模型记录")
	}
	owner, _ := record.Interface().(EncryptedFieldIdentity)
	if box == nil || owner == nil {
		return nil, "", errors.New("缺少字段加密器或模型身份")
	}
	identity := owner.EncryptionIdentity(field.DBName)
	if identity == "" {
		return nil, "", errors.New("缺少加密字段的资源身份")
	}
	return box, identity, nil
}

func (encryptedSerializer) Value(ctx context.Context, field *schema.Field, record reflect.Value, value any) (any, error) {
	box, identity, err := encryptedFieldContext(ctx, field, record)
	if err != nil {
		// 驱动包装 Valuer 错误时会打印原始参数。返回 SQL NULL，由非空约束拒绝写入。
		return nil, nil
	}
	var encoded string
	switch plain := value.(type) {
	case string:
		encoded, err = box.EncryptField([]byte(plain), identity)
	case []byte:
		encoded, err = box.EncryptField(plain, identity)
	default:
		return nil, nil
	}
	if err != nil {
		return nil, nil
	}
	return encoded, nil
}

// guardEncryptedFieldWrite 拦截绕过加密模型标签的写法。
func guardEncryptedFieldWrite(tx *gorm.DB) {
	model := tx.Statement.Schema
	dest := reflect.Indirect(reflect.ValueOf(tx.Statement.Dest))
	if model == nil || !dest.IsValid() {
		return
	}
	if dest.Kind() == reflect.Struct {
		if dest.Type() == model.ModelType {
			return
		}
		for _, field := range model.Fields {
			if _, encrypted := field.Serializer.(encryptedSerializer); encrypted {
				_ = tx.AddError(errors.New("加密模型的写入必须使用同一模型类型"))
				return
			}
		}
		return
	}
	check := func(values map[string]any) {
		for column := range values {
			if field := model.LookUpField(column); field != nil {
				if _, encrypted := field.Serializer.(encryptedSerializer); encrypted {
					_ = tx.AddError(errors.New("加密字段必须通过结构体写入"))
					return
				}
			}
		}
	}
	switch values := dest.Interface().(type) {
	case map[string]any:
		check(values)
	case []map[string]any:
		for _, row := range values {
			check(row)
			if tx.Error != nil {
				return
			}
		}
	}
}

func (encryptedSerializer) Scan(ctx context.Context, field *schema.Field, record reflect.Value, dbValue any) error {
	box, identity, err := encryptedFieldContext(ctx, field, record)
	if err != nil {
		return err
	}
	var encoded string
	switch value := dbValue.(type) {
	case string:
		encoded = value
	case []byte:
		encoded = string(value)
	default:
		return errors.New("加密字段数据库类型须为非空 TEXT")
	}
	plain, err := box.DecryptField(encoded, identity)
	if err != nil {
		return err
	}
	value := field.ReflectValueOf(ctx, record)
	switch value.Type() {
	case reflect.TypeFor[string]():
		value.SetString(string(plain))
	case reflect.TypeFor[[]byte]():
		value.SetBytes(plain)
	default:
		return errors.New("加密字段须为 string 或 []byte")
	}
	return nil
}

// EncryptedFieldIndex 绑定等值查询索引列及工作空间等业务作用域。
type EncryptedFieldIndex struct {
	box    *security.SecretBox
	column clause.Column
	scope  string
}

func NewEncryptedFieldIndex(box *security.SecretBox, table, column, scope string) EncryptedFieldIndex {
	return EncryptedFieldIndex{box: box, column: clause.Column{Table: table, Name: column}, scope: scope}
}

// Value 生成独立的索引列值。索引和原值应在同一条写入语句中更新。
func (i EncryptedFieldIndex) Value(plaintext string) (string, error) {
	if i.column.Table == "" || i.column.Name == "" {
		return "", errors.New("缺少加密字段索引列")
	}
	return i.box.FieldIndex(i.column.Table+"."+i.column.Name, i.scope, plaintext)
}

// Where 对一个或多个明文做等值匹配。调用方仍须应用查询的业务权限条件。
func (i EncryptedFieldIndex) Where(tx *gorm.DB, plaintexts ...string) (*gorm.DB, error) {
	values := make([]any, len(plaintexts))
	for n, plaintext := range plaintexts {
		value, err := i.Value(plaintext)
		if err != nil {
			return nil, err
		}
		values[n] = value
	}
	return tx.Where(clause.IN{Column: i.column, Values: values}), nil
}
