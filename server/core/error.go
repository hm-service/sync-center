package core

// Error 是协议错误：状态码、错误码与文案 key 在业务层决定，HTTP 层按请求语言渲染。
type Error struct {
	Status int
	Code   string
	Key    string
	Args   []any
}

// Error 用于日志：标识符保持英文。
func (e *Error) Error() string { return e.Code + ": " + e.Key }

// Fail 构造协议错误；文案参数按 {0}、{1} 的顺序填入。
func Fail(status int, code, key string, args ...any) *Error {
	return &Error{Status: status, Code: code, Key: key, Args: args}
}

var (
	ErrLaneUnknown    = Fail(404, "LANE_UNKNOWN", "app.error.lane_unknown")
	ErrDeviceOwned    = Fail(403, "DEVICE_OWNED", "app.error.device_owned")
	ErrNonceReplay    = Fail(409, "NONCE_REPLAY", "app.error.nonce_replay")
	ErrSnapshotAbsent = Fail(404, "SNAPSHOT_NOT_FOUND", "app.error.snapshot_absent")
	ErrBlobAbsent     = Fail(404, "BLOB_NOT_FOUND", "app.error.blob_absent")
)
