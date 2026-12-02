package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sunshanpeng/yumme/internal/infra/store/model"
	"github.com/sunshanpeng/yumme/internal/lib/security"
	"gorm.io/gorm"
)

func TestInstanceKeyEnsureIsSharedAcrossKeyrings(t *testing.T) {
	db := openIsolatedStore(t)
	box, first := newTestKeyring(t, db)
	second := NewWorkspaceKeyring(db, box)
	ctx := context.Background()

	if _, err := first.InstanceCipher(ctx, model.InstanceKeyAccounts); !errors.Is(err, ErrInstanceKeyMissing) {
		t.Fatalf("尚未创建时必须报密钥缺失: %v", err)
	}
	var count int64
	if err := db.Model(&model.InstanceDataKey{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("读取不能创建密钥: 行数=%d 错误=%v", count, err)
	}

	// 两个密钥环模拟两个同时启动的控制面实例：并发确保只会留下一行，两边最终用同一把密钥。
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < cap(errs); i++ {
		keyring := first
		if i%2 == 1 {
			keyring = second
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- keyring.EnsureInstanceKey(ctx, model.InstanceKeyAccounts)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.InstanceDataKey{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("并发确保后必须只有一行: 行数=%d 错误=%v", count, err)
	}
	// 重复确保是空操作，不会换密钥。
	if err := first.EnsureInstanceKey(ctx, model.InstanceKeyAccounts); err != nil {
		t.Fatal(err)
	}

	// 第三个没有缓存的密钥环按库里的密文重新加载，必须得到同一把密钥。
	third := NewWorkspaceKeyring(db, box)
	ciphertexts := map[string]bool{}
	for _, keyring := range []*WorkspaceKeyring{first, second, third} {
		cipher, err := keyring.InstanceCipher(ctx, model.InstanceKeyAccounts)
		if err != nil {
			t.Fatal(err)
		}
		encrypted, err := cipher.EncryptField([]byte("person@example.invalid"), "email")
		if err != nil {
			t.Fatal(err)
		}
		ciphertexts[encrypted] = true
	}
	if len(ciphertexts) != 1 {
		t.Fatal("所有密钥环必须使用库里同一把实例数据密钥")
	}

	// 不同用途互相独立，各有各的密钥。
	if err := first.EnsureInstanceKey(ctx, "reports"); err != nil {
		t.Fatal(err)
	}
	accounts, _ := first.InstanceCipher(ctx, model.InstanceKeyAccounts)
	reports, _ := first.InstanceCipher(ctx, "reports")
	left, _ := accounts.EncryptField([]byte("same"), "email")
	right, _ := reports.EncryptField([]byte("same"), "email")
	if left == right {
		t.Fatal("不同用途必须使用不同的数据密钥")
	}
}

func TestInstanceCipherRejectsBrokenKeysAndNeverRegenerates(t *testing.T) {
	db := openIsolatedStore(t)
	box, keys := newTestKeyring(t, db)
	ctx := context.Background()

	// 按别的用途封装的密钥写进 accounts 行：解封必须失败，也不能被当成缺失而重新生成覆盖。
	dataKey, err := security.GenerateInstanceDataKey()
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := box.WrapInstanceDataKey("other", dataKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.InstanceDataKey{Purpose: model.InstanceKeyAccounts, EncryptedDataKey: wrapped}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := keys.InstanceCipher(ctx, model.InstanceKeyAccounts); err == nil || errors.Is(err, ErrInstanceKeyMissing) {
		t.Fatalf("损坏的密钥必须报解封失败，而不是缺失: %v", err)
	}
	if err := keys.EnsureInstanceKey(ctx, model.InstanceKeyAccounts); err == nil {
		t.Fatal("确保实例密钥遇到损坏的行必须报错，不能重新生成")
	}
	var stored string
	if err := db.Model(&model.InstanceDataKey{}).Where("purpose = ?", model.InstanceKeyAccounts).Select("encrypted_data_key").Take(&stored).Error; err != nil || stored != wrapped {
		t.Fatal("损坏的行不能被改写")
	}

	// 换一把主密钥：同样必须失败。
	otherBox, err := security.NewSecretBox("AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewWorkspaceKeyring(db, otherBox).InstanceCipher(ctx, model.InstanceKeyAccounts); err == nil {
		t.Fatal("主密钥不一致必须解封失败")
	}
	if _, err := NewWorkspaceKeyring(nil, box).InstanceCipher(ctx, model.InstanceKeyAccounts); err == nil {
		t.Fatal("密钥环没有数据库必须报错")
	}
	if _, err := keys.InstanceCipher(ctx, ""); err == nil {
		t.Fatal("用途为空必须报错")
	}
}

// 迁移基线在开发期会原地修改，早于 instance_data_keys 引入的库不会补建该表：
// 启动时要明确告诉使用者按空库重建，而不是只抛出一句 relation does not exist。
func TestInstanceKeyReportsSchemaOlderThanBaseline(t *testing.T) {
	db := openIsolatedStore(t)
	_, keys := newTestKeyring(t, db)
	if err := db.Exec("DROP TABLE instance_data_keys").Error; err != nil {
		t.Fatal(err)
	}
	err := keys.EnsureInstanceKey(context.Background(), model.InstanceKeyAccounts)
	if err == nil || !strings.Contains(err.Error(), "空库重建") {
		t.Fatalf("缺少表时必须提示空库重建: %v", err)
	}
}

// newContactStore 建立带实例数据密钥和两个账号（id 1、2）的隔离库。
func newContactStore(t *testing.T) (*gorm.DB, *security.SecretBox, *WorkspaceKeyring) {
	t.Helper()
	db := openIsolatedStore(t)
	box, keys := newTestKeyring(t, db)
	if err := keys.EnsureInstanceKey(context.Background(), model.InstanceKeyAccounts); err != nil {
		t.Fatal(err)
	}
	for _, user := range []model.User{{ID: "1", Username: "alice"}, {ID: "2", Username: "bob"}} {
		user.PasswordHash, user.Status, user.AuthVersion = "unused", model.UserActive, 1
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db, box, keys
}

func setContact(db *gorm.DB, box *security.SecretBox, keys *WorkspaceKeyring, id string, fields []string, email, phone string) error {
	contact := model.UserContact{ID: id, Email: email, Phone: phone}
	return WithFieldEncryption(db, box, keys).Model(&contact).Select(fields).Updates(&contact).Error
}

func rawContact(t *testing.T, db *gorm.DB, id string) (email, phone *string) {
	t.Helper()
	var row struct{ Email, Phone *string }
	if err := db.Table("users").Select("email, phone").Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row.Email, row.Phone
}

func TestUserContactIsEncryptedNullableAndSearchable(t *testing.T) {
	db, box, keys := newContactStore(t)
	const aliceEmail, bobEmail, phone = "alice@example.invalid", "bob@example.invalid", "+8613800138000"

	// 联系方式列初始为 NULL：读出为空串，而且不需要密钥。
	var empty model.UserContact
	if err := db.Take(&empty, "id = ?", "1").Error; err != nil || empty.Email != "" || empty.Phone != "" {
		t.Fatalf("NULL 必须还原为空串且不依赖密钥: %v %+v", err, empty)
	}

	if err := setContact(db, box, keys, "1", []string{"Email", "Phone"}, aliceEmail, phone); err != nil {
		t.Fatal(err)
	}
	email, stored := rawContact(t, db, "1")
	for column, value := range map[string]*string{"email": email, "phone": stored} {
		if value == nil || !strings.HasPrefix(*value, "ENC(v2.") {
			t.Fatalf("%s 必须以 ENC(v2.…) 密文保存: %v", column, value)
		}
		if strings.Contains(*value, "alice") || strings.Contains(*value, "8613800138000") {
			t.Fatalf("%s 的密文不能含明文", column)
		}
	}
	var got model.UserContact
	if err := WithFieldEncryption(db, box, keys).Take(&got, "id = ?", "1").Error; err != nil || got.Email != aliceEmail || got.Phone != phone {
		t.Fatalf("读取必须自动解密: %v %+v", err, got)
	}

	// 同一规范化原值得到同一密文，所以邮箱的唯一约束能判重；错误里不能带出明文。
	err := setContact(db, box, keys, "2", []string{"Email"}, aliceEmail, "")
	var pgError *pgconn.PgError
	if err == nil || !errors.As(err, &pgError) || pgError.ConstraintName != "users_email_key" || strings.Contains(err.Error(), aliceEmail) {
		t.Fatalf("同一邮箱写到第二个账号必须被 users_email_key 拒绝: %v", err)
	}
	if err := setContact(db, box, keys, "2", []string{"Email", "Phone"}, bobEmail, phone); err != nil {
		t.Fatalf("手机号不要求唯一: %v", err)
	}

	for _, test := range []struct {
		column string
		values []string
		want   []string
	}{
		{column: "email", values: []string{aliceEmail}, want: []string{"1"}},
		{column: "email", values: []string{aliceEmail, bobEmail, "none@example.invalid"}, want: []string{"1", "2"}},
		{column: "email", values: []string{"none@example.invalid"}},
		{column: "phone", values: []string{phone}, want: []string{"1", "2"}},
	} {
		query, err := WhereInstanceSearchableField(db.Model(&model.UserContact{}), keys, model.InstanceKeyAccounts, test.column, test.values...)
		if err != nil {
			t.Fatal(err)
		}
		var found []model.UserContact
		if err := query.Order("id").Find(&found).Error; err != nil || len(found) != len(test.want) {
			t.Fatalf("%s 匹配 %v: 行数=%d 期待=%d 错误=%v", test.column, test.values, len(found), len(test.want), err)
		}
		for i, row := range found {
			if row.ID != test.want[i] || (test.column == "email" && row.Email == "") || (test.column == "phone" && row.Phone != phone) {
				t.Fatalf("匹配结果或解密不符: %+v", row)
			}
		}
	}

	// 清空写 NULL，不影响另一列；清空不需要密钥。
	if err := setContact(db, box, keys, "1", []string{"Email"}, "", ""); err != nil {
		t.Fatal(err)
	}
	email, stored = rawContact(t, db, "1")
	if email != nil || stored == nil {
		t.Fatalf("清空邮箱必须写 NULL 且手机号不变: email=%v phone=%v", email, stored)
	}
	if err := db.Model(&model.UserContact{ID: "1"}).Select("Phone").Updates(&model.UserContact{ID: "1"}).Error; err != nil {
		t.Fatalf("清空不应依赖密钥: %v", err)
	}
	if _, stored = rawContact(t, db, "1"); stored != nil {
		t.Fatal("没有密钥环时也必须能清空手机号")
	}
}

func TestUserContactWriteFailsClosed(t *testing.T) {
	db, box, keys := newContactStore(t)
	const plaintext = "alice@example.invalid"
	if err := setContact(db, box, keys, "1", []string{"Email"}, plaintext, ""); err != nil {
		t.Fatal(err)
	}
	before, _ := rawContact(t, db, "1")

	// 没有加密上下文的非空写入：不能静默写成 NULL 丢掉旧值，也不能写出明文，必须被格式约束拒绝。
	err := db.Model(&model.UserContact{ID: "1"}).Select("Email").Updates(&model.UserContact{ID: "1", Email: "other@example.invalid"}).Error
	var pgError *pgconn.PgError
	if err == nil || !errors.As(err, &pgError) || pgError.Code != "23514" || strings.Contains(err.Error(), "other@example.invalid") {
		t.Fatalf("缺少加密上下文的写入必须被 CHECK 拒绝且不带明文: %v", err)
	}
	// 实例数据密钥不存在时同样失败关闭。
	emptyDB := openIsolatedStore(t)
	emptyBox, emptyKeys := newTestKeyring(t, emptyDB)
	if err := emptyDB.Create(&model.User{ID: "1", Username: "alice", PasswordHash: "unused", Status: model.UserActive, AuthVersion: 1}).Error; err != nil {
		t.Fatal(err)
	}
	err = setContact(emptyDB, emptyBox, emptyKeys, "1", []string{"Email"}, plaintext, "")
	if err == nil || !errors.As(err, &pgError) || pgError.Code != "23514" || strings.Contains(err.Error(), plaintext) {
		t.Fatalf("缺少实例数据密钥的写入必须被 CHECK 拒绝且不带明文: %v", err)
	}
	if after, _ := rawContact(t, emptyDB, "1"); after != nil {
		t.Fatal("被拒绝的写入不能留下任何值")
	}
	if after, _ := rawContact(t, db, "1"); after == nil || before == nil || *after != *before {
		t.Fatal("被拒绝的写入不能改动已有密文")
	}
	// 绕过结构体标签的写法同样被拦截。
	err = db.Model(&model.UserContact{}).Where("id = ?", "1").Update("Email", plaintext).Error
	if err == nil || !strings.Contains(err.Error(), "必须通过结构体写入") {
		t.Fatalf("必须拦截绕过标签的写入: %v", err)
	}
}
