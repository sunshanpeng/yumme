package objectstore

// PartSize 与 HeadSize 是 S3 实现里的缓冲边界，供 storetest 的契约测试构造边界用例。
// 契约测试本身在 storetest 子包，避免生产二进制通过本包链接 testing。
const (
	PartSize = partSize
	HeadSize = headSize
)
