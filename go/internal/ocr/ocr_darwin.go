//go:build darwin && cgo

package ocr

/*
#cgo darwin CFLAGS: -fobjc-arc
#cgo darwin LDFLAGS: -framework Vision -framework Foundation -framework ImageIO -framework CoreGraphics
#include <stdlib.h>
char *sbk_vision_ocr(const void *data, size_t len, const char *langs, int fast);
void sbk_vision_free(char *s);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unsafe"
)

// Available 报告当前构建是否支持 OCR（macOS + cgo 时为 true）。
func Available() bool { return true }

type visionResponse struct {
	Lines []struct {
		Text       string  `json:"text"`
		Confidence float64 `json:"confidence"`
	} `json:"lines"`
	Error string `json:"error"`
}

// recognize 调用 Vision VNRecognizeTextRequest。C 侧返回 JSON：{"lines":[{"text":...,"confidence":...}]} 或 {"error":"..."}。
func recognize(data []byte, langs []string, fast bool) ([]Line, error) {
	if len(data) == 0 {
		return nil, errors.New("image data is empty")
	}
	// C.CBytes 复制一份交给 C 侧，避免把 Go 内存指针暴露给 C 代码长期持有。
	ptr := C.CBytes(data)
	defer C.free(ptr)
	cLangs := C.CString(strings.Join(langs, ","))
	defer C.free(unsafe.Pointer(cLangs))
	fastInt := C.int(0)
	if fast {
		fastInt = 1
	}
	out := C.sbk_vision_ocr(ptr, C.size_t(len(data)), cLangs, fastInt)
	if out == nil {
		return nil, errors.New("Vision OCR 返回空结果")
	}
	defer C.sbk_vision_free(out)

	var resp visionResponse
	if err := json.Unmarshal([]byte(C.GoString(out)), &resp); err != nil {
		return nil, fmt.Errorf("decode Vision OCR result: %w", err)
	}
	if resp.Error != "" {
		return nil, errors.New(resp.Error)
	}
	lines := make([]Line, 0, len(resp.Lines))
	for _, item := range resp.Lines {
		text := strings.TrimSpace(item.Text)
		if text == "" {
			continue
		}
		lines = append(lines, Line{Text: text, Confidence: item.Confidence})
	}
	return lines, nil
}
