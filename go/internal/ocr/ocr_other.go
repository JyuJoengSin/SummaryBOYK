//go:build !darwin || !cgo

package ocr

// Available 报告当前构建是否支持 OCR：非 macOS 或未启用 cgo 时为 false。
func Available() bool { return false }

func recognize(_ []byte, _ []string, _ bool) ([]Line, error) {
	return nil, ErrUnsupported
}
