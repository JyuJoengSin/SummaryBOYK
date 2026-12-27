package pricing

import (
	"math"
	"testing"
	"time"
)

func beijing(year int, month time.Month, day, hour int) time.Time {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	return time.Date(year, month, day, hour, 0, 0, 0, loc)
}

func TestIsPeak(t *testing.T) {
	// 2026-12-26 是星期六：全天空闲
	sat := beijing(2026, 12, 26, 10)
	if IsPeak(sat) {
		t.Fatal("Saturday should be off-peak")
	}
	// 2026-12-28 是星期一 10:00：高峰
	monPeak := beijing(2026, 12, 28, 10)
	if !IsPeak(monPeak) {
		t.Fatal("Monday 10:00 should be peak")
	}
	// 星期一 13:00：午间空闲
	monNoon := beijing(2026, 12, 28, 13)
	if IsPeak(monNoon) {
		t.Fatal("Monday 13:00 should be off-peak")
	}
	// 星期一 18:00：高峰结束
	monEvening := beijing(2026, 12, 28, 18)
	if IsPeak(monEvening) {
		t.Fatal("Monday 18:00 should be off-peak")
	}
}

func TestEstimateCost(t *testing.T) {
	sat := beijing(2026, 12, 26, 10)
	monPeak := beijing(2026, 12, 28, 10)

	off := EstimateCost(0, 1_000_000, 1_000_000, "deepseek-flash", sat)
	if off.Model != "deepseek-flash" || off.Peak {
		t.Fatalf("unexpected off-peak estimate: %+v", off)
	}
	if math.Abs(off.CostCNY-(1.0+4.0)) > 1e-9 {
		t.Fatalf("off-peak cost = %v", off.CostCNY)
	}

	peak := EstimateCost(0, 1_000_000, 1_000_000, "deepseek-flash", monPeak)
	if !peak.Peak || math.Abs(peak.CostCNY-(2.0+8.0)) > 1e-9 {
		t.Fatalf("peak estimate = %+v", peak)
	}

	pro := EstimateCost(0, 1_000_000, 1_000_000, "deepseek-v4-pro", sat)
	if pro.Model != "deepseek-v4-pro" || math.Abs(pro.CostCNY-(4.5+13.5)) > 1e-9 {
		t.Fatalf("pro estimate = %+v", pro)
	}

	// 缓存命中与未命中分别计价
	cached := EstimateCost(1_000_000, 0, 0, "deepseek-flash", sat)
	if math.Abs(cached.CostCNY-0.02) > 1e-9 {
		t.Fatalf("cache-hit cost = %v", cached.CostCNY)
	}
}
