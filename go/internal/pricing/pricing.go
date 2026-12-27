// Package pricing 按 DeepSeek 官方价目估算费用（元 / 百万 tokens）。
// 来源：https://api-docs.deepseek.com/zh-cn/quick_start/pricing
package pricing

import (
	"strings"
	"time"
)

// Rates 是每百万 tokens 的价格（人民币元）。
type Rates struct {
	CacheHit  float64
	CacheMiss float64
	Output    float64
}

// Estimate 是一次费用估算结果。
type Estimate struct {
	Model   string
	Rates   Rates
	Peak    bool
	CostCNY float64
}

// IsPeak 判断给定时间是否处于高峰时段：北京时间周一至周五 9:00-12:00、14:00-18:00。
// 不处理中国法定节假日。
func IsPeak(t time.Time) bool {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	bt := t.In(loc)
	wd := bt.Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return false
	}
	h := bt.Hour()
	return (h >= 9 && h < 12) || (h >= 14 && h < 18)
}

// RatesForModel 按模型名取价。deepseek-flash 及旧别名按 Flash 计费；含 pro 的按 v4-pro 计费。
func RatesForModel(model string, peak bool) (string, Rates) {
	if strings.Contains(strings.ToLower(model), "pro") {
		return "deepseek-v4-pro", ratesPro(peak)
	}
	return "deepseek-flash", ratesFlash(peak)
}

func ratesPro(peak bool) Rates {
	if peak {
		return Rates{CacheHit: 0.30, CacheMiss: 9.0, Output: 27.0}
	}
	return Rates{CacheHit: 0.15, CacheMiss: 4.5, Output: 13.5}
}

func ratesFlash(peak bool) Rates {
	if peak {
		return Rates{CacheHit: 0.04, CacheMiss: 2.0, Output: 8.0}
	}
	return Rates{CacheHit: 0.02, CacheMiss: 1.0, Output: 4.0}
}

// EstimateCost 按 usage 与模型名估算费用。
func EstimateCost(cacheHitTokens, cacheMissTokens, completionTokens int, model string, at time.Time) Estimate {
	peak := IsPeak(at)
	name, rates := RatesForModel(model, peak)
	const million = 1_000_000.0
	cost := float64(cacheHitTokens)/million*rates.CacheHit +
		float64(cacheMissTokens)/million*rates.CacheMiss +
		float64(completionTokens)/million*rates.Output
	return Estimate{Model: name, Rates: rates, Peak: peak, CostCNY: cost}
}
