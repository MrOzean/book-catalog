package cpulimit

import (
	"context"
	"testing"
	"time"
)

// fakeClock — управляемые часы и счётчик CPU для тестов монитора.
type fakeClock struct {
	now time.Time
	cpu float64
}

func (clock *fakeClock) advance(elapsed time.Duration, cpuSeconds float64) {
	clock.now = clock.now.Add(elapsed)
	clock.cpu += cpuSeconds
}

func newTestMonitor(maxPercent, numCPU int, clock *fakeClock) *Monitor {
	return &Monitor{
		maxPercent: float64(maxPercent),
		numCPU:     numCPU,
		now:        func() time.Time { return clock.now },
		readCPU:    func() float64 { return clock.cpu },
	}
}

// burn создаёт устойчивую загрузку: за каждый интервал сэмплирования
// процесс тратит cpuFraction от всей мощности машины.
func burn(monitor *Monitor, clock *fakeClock, numCPU int, cpuFraction float64, steps int) {
	for range steps {
		clock.advance(sampleInterval, cpuFraction*sampleInterval.Seconds()*float64(numCPU))
		monitor.sample()
	}
}

func TestThrottleNoopWhenDisabled(t *testing.T) {
	t.Parallel()

	monitor := New(0)
	if err := monitor.Throttle(context.Background()); err != nil {
		t.Fatalf("Throttle() error = %v", err)
	}
	// nil-монитор — тоже no-op (enrich зовёт Throttle без проверки).
	var nilMonitor *Monitor
	if err := nilMonitor.Throttle(context.Background()); err != nil {
		t.Fatalf("nil Throttle() error = %v", err)
	}
}

func TestThrottlePassesUnderBudget(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{now: time.Now()}
	monitor := newTestMonitor(50, 4, clock)
	// Первая точка — базовая.
	monitor.sample()
	// Загрузка 25% машины при бюджете 50% — проходит без пауз.
	burn(monitor, clock, 4, 0.25, 5)

	if err := monitor.Throttle(context.Background()); err != nil {
		t.Fatalf("Throttle() error = %v", err)
	}
}

func TestThrottleBlocksOverBudget(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{now: time.Now()}
	monitor := newTestMonitor(25, 2, clock)
	monitor.sample()
	// Загрузка 100% машины при бюджете 25%: EMA быстро переваливает порог.
	burn(monitor, clock, 2, 1.0, 10)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := monitor.Throttle(ctx); err == nil {
		t.Fatal("Throttle() над бюджетом error = nil, want отмену по контексту")
	}
}

func TestUsageRecoversAfterLoadStops(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{now: time.Now()}
	monitor := newTestMonitor(25, 2, clock)
	monitor.sample()
	burn(monitor, clock, 2, 1.0, 10)
	if monitor.Usage() < 0.25 {
		t.Fatalf("Usage() = %v, want заметно выше бюджета", monitor.Usage())
	}

	// Нагрузка прекратилась: EMA спадает, Throttle снова пропускает.
	burn(monitor, clock, 2, 0.0, 20)
	if err := monitor.Throttle(context.Background()); err != nil {
		t.Fatalf("Throttle() после спада нагрузки error = %v", err)
	}
}

func TestSampleIgnoresCounterSpikes(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{now: time.Now()}
	monitor := newTestMonitor(50, 4, clock)
	monitor.sample()
	// Счётчик CPU «прыгнул назад» (глюк источника): всплеск игнорируется,
	// usage не уходит в минус.
	clock.now = clock.now.Add(sampleInterval)
	clock.cpu -= 100
	monitor.sample()
	if monitor.Usage() < 0 {
		t.Fatalf("Usage() = %v, want >= 0", monitor.Usage())
	}
}
