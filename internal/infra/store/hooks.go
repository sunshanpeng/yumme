package store

import (
	"context"
	"reflect"
	"strconv"

	"gorm.io/gorm"
)

type actorKey struct{}

// WithActor 把当前操作者（授权主体的用户标识）写入上下文；写入回调据此
// 填充 created_by / updated_by。授权内核 Do/DoInTx 统一注入，内部任务与
// 机器创建没有 actor，审计列使用数据库的 NULL。
func WithActor(ctx context.Context, actorID string) context.Context {
	return context.WithValue(ctx, actorKey{}, actorID)
}

// ActorFromContext 读取上下文中的操作者标识，无注入时返回空串。
func ActorFromContext(ctx context.Context) string {
	value, _ := ctx.Value(actorKey{}).(string)
	return value
}

// RegisterModelHooks 注册数据库设计规范的统一落地点：
//   - Create：上下文有操作者时填充未设置的 created_by / updated_by。
//   - Update：上下文有操作者时刷新 updated_by。
//     主键由数据库生成，created_at / updated_at 由 GORM 维护。
func RegisterModelHooks(db *gorm.DB) {
	db.Callback().Create().Before("gorm:before_create").Register("yummy:fill_model", fillOnCreate)
	db.Callback().Update().Before("gorm:before_update").Register("yummy:fill_updated_by", fillOnUpdate)
	db.Callback().Create().Before("yummy:fill_model").Register("yummy:guard_encrypted_fields", guardEncryptedFieldWrite)
	db.Callback().Update().Before("yummy:fill_updated_by").Register("yummy:guard_encrypted_fields", guardEncryptedFieldWrite)
}

func fillOnCreate(tx *gorm.DB) {
	if tx.Error != nil || tx.Statement == nil || tx.Statement.Schema == nil {
		return
	}
	value := reflect.ValueOf(tx.Statement.Dest)
	for value.Kind() == reflect.Ptr {
		value = value.Elem()
	}
	actor := ActorFromContext(tx.Statement.Context)
	if actor == "" {
		return
	}
	switch value.Kind() {
	case reflect.Struct:
		fillCreateActor(tx, value, actor)
	case reflect.Slice, reflect.Array:
		for i := 0; i < value.Len(); i++ {
			fillCreateActor(tx, value.Index(i), actor)
		}
	}
}

func fillCreateActor(tx *gorm.DB, value reflect.Value, actor string) {
	if value.Kind() == reflect.Ptr {
		value = value.Elem()
	}
	fillAuditField(tx, value, "created_by", actor)
	fillAuditField(tx, value, "updated_by", actor)
}

func fillAuditField(tx *gorm.DB, value reflect.Value, dbName, actor string) {
	if field, found := tx.Statement.Schema.FieldsByDBName[dbName]; found {
		if _, zero := field.ValueOf(tx.Statement.Context, value); zero {
			_ = tx.AddError(field.Set(tx.Statement.Context, value, actorFieldValue(field.FieldType, actor)))
		}
	}
}

func actorFieldValue(fieldType reflect.Type, actor string) any {
	switch fieldType {
	case reflect.TypeFor[*string]():
		return &actor
	case reflect.TypeFor[*int64]():
		id, _ := strconv.ParseInt(actor, 10, 64)
		return &id
	default:
		return actor
	}
}

// fillOnUpdate 更新路径填充 updated_by（updated_at 由 GORM 按字段名自动维护）。
// updated_by 的语义是“本次更新由谁执行”：无条件覆盖写入而不是仅在为空时填充，
// 否则行上会一直保留上一个操作者（如空间改名成功后 updated_by 仍是创建者）。
// Updates(map) 的列集合不在结构体反射面内，经 Statement.SetColumn 注入列；
// 调用方显式提供的 updated_by 同样被覆盖，本回调是更新写路径的统一裁决点。
func fillOnUpdate(tx *gorm.DB) {
	if tx.Error != nil || tx.Statement == nil || tx.Statement.Schema == nil {
		return
	}
	actor := ActorFromContext(tx.Statement.Context)
	if actor == "" {
		return
	}
	if field, found := tx.Statement.Schema.FieldsByDBName["updated_by"]; found {
		tx.Statement.SetColumn("updated_by", actorFieldValue(field.FieldType, actor), true)
	}
}
