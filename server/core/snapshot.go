package core

// Meta 是快照首行，也是列表接口返回的形态。
type Meta struct {
	Seq        uint64 `json:"seq"`
	CreatedAt  int64  `json:"createdAt"`
	Parent     uint64 `json:"parent"`
	Nonce      uint64 `json:"nonce"`
	TotalBytes int64  `json:"totalBytes"`
	FileCount  int    `json:"fileCount"`
}
