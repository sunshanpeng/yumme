// Package objectstore 适配 S3 兼容的对象存储（默认 RustFS），保存控制面需要的大文件，
// 目前只有源码归档。控制面不依赖本地磁盘，大文件只经本包读写。
// 业务代码只依赖 Store 接口，不出现 SDK 类型。
package objectstore

import (
	"context"
	"errors"
	"io"
	"time"
)

var (
	ErrInvalid     = errors.New("对象存储配置无效")
	ErrNotFound    = errors.New("对象不存在")
	ErrUnavailable = errors.New("对象存储不可用")
)

// Info 描述一个已存在的对象。
type Info struct {
	Key          string
	Size         int64
	LastModified time.Time
}

// Store 是控制面使用的对象存储。实现必须并发安全。
type Store interface {
	// Put 保存 body 的全部内容并在完成后原子可见；写入失败或 ctx 取消不会留下可见对象。
	// body 不要求可回退。已存在的同名对象会被覆盖。实现返回实际写入的字节数，
	// 调用方据此与期望长度比对，存储本身不校验调用方声明的长度。
	Put(ctx context.Context, key string, body io.Reader) (written int64, err error)
	// Open 返回对象内容和长度，对象不存在返回 ErrNotFound。调用方负责关闭。
	Open(ctx context.Context, key string) (io.ReadCloser, int64, error)
	// Stat 返回对象信息，对象不存在返回 ErrNotFound。
	Stat(ctx context.Context, key string) (Info, error)
	// Copy 在存储内部把 source 复制为 destination，内容不经过控制面。
	// 复制完成后 destination 才可见；source 不存在返回 ErrNotFound；destination 已存在则覆盖。
	// 对象存储没有改名，调用方需要“先在临时键校验、再提交到最终键”时用 Copy 加 Delete。
	Copy(ctx context.Context, source, destination string) error
	// Delete 删除对象，对象不存在视为成功。
	Delete(ctx context.Context, key string) error
	// List 按键的字典序遍历 prefix 下的全部对象。fn 返回错误时立即停止并原样返回该错误。
	List(ctx context.Context, prefix string, fn func(Info) error) error
	// Check 验证存储可用于持久化：桶存在，并且能写入、读回、删除一个探针对象。
	Check(ctx context.Context) error
}
