// Package cpulimit ограничивает потребление CPU тяжёлыми фоновыми
// операциями. Лимитеры параллелизма (число воркеров) ограничивают потоки,
// но не CPU как таковой: на двухъядерном NAS даже один тяжёлый поток —
// половина машины. Монитор измеряет фактическое потребление CPU процессом
// (runtime/metrics) и притормаживает фоновых воркеров при превышении
// бюджета (BOOKCATALOG_BACKGROUND_MAX_CPU_PERCENT, процент от всей
// мощности машины). Пакет общий для любых CPU-ёмких фоновых задач:
// воркер периодически зовёт Throttle в своём цикле.
//
// Измеряется CPU всего процесса, а не только фоновых воркеров — это
// осознанно: когда сервер занят интерактивной нагрузкой (отдача контента,
// поиск), фон автоматически уступает ей процессор.
package cpulimit

import (
	"context"
	"runtime"
	"runtime/metrics"
	"sync"
	"time"
)

// sampleInterval — минимальный интервал между замерами CPU: чаще сэмплировать
// runtime/metrics бессмысленно (шум), а воркеры зовут Throttle на каждую
// запись архива.
const sampleInterval = 250 * time.Millisecond

// throttlePause — пауза одного такта притормаживания: после неё usage
// пересчитывается, и воркер либо продолжает, либо ждёт ещё.
const throttlePause = 100 * time.Millisecond

// emaAlpha — сглаживание скользящего среднего usage: одиночный всплеск
// (например, GC) не должен останавливать фон, устойчивая загрузка — должна.
const emaAlpha = 0.4

// Monitor — регулятор фоновой нагрузки по фактическому CPU процесса.
// Потокобезопасен: Throttle зовут все воркеры фоновой задачи.
type Monitor struct {
	maxPercent float64
	numCPU     int

	// Подменяемые в тестах источники времени и CPU.
	now     func() time.Time
	readCPU func() float64

	mu      sync.Mutex
	usage   float64 // EMA доли от всей мощности машины (0..1)
	lastCPU float64
	lastAt  time.Time
}

// New создаёт монитор с бюджетом maxPercent процентов от всей мощности
// машины (1..100); 0 и меньше — без ограничения (Throttle — no-op).
func New(maxPercent int) *Monitor {
	return &Monitor{
		maxPercent: float64(maxPercent),
		numCPU:     runtime.NumCPU(),
		now:        time.Now,
		readCPU:    processCPUSeconds,
	}
}

// processCPUSeconds возвращает суммарное процессорное время процесса
// (user+system) в секундах.
func processCPUSeconds() float64 {
	samples := []metrics.Sample{{Name: "/cpu/classes/total:cpu-seconds"}}
	metrics.Read(samples)
	return samples[0].Value.Float64()
}

// Throttle блокируется, пока потребление CPU процессом превышает бюджет.
// Вызывается фоновыми воркерами периодически — на каждую порцию работы
// (запись архива, файл, страница документа). Отмена контекста прерывает
// ожидание. При выключенном лимите — дешёвый no-op.
func (monitor *Monitor) Throttle(ctx context.Context) error {
	if monitor == nil || monitor.maxPercent <= 0 {
		return nil
	}
	for {
		monitor.sample()
		monitor.mu.Lock()
		over := monitor.usage*100 > monitor.maxPercent
		monitor.mu.Unlock()
		if !over {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(throttlePause):
		}
	}
}

// sample обновляет EMA usage, если с прошлого замера прошёл sampleInterval.
func (monitor *Monitor) sample() {
	monitor.mu.Lock()
	defer monitor.mu.Unlock()

	now := monitor.now()
	elapsed := now.Sub(monitor.lastAt)
	if !monitor.lastAt.IsZero() && elapsed < sampleInterval {
		return
	}
	cpu := monitor.readCPU()
	if monitor.lastAt.IsZero() {
		// Первый замер — только базовая точка, usage ещё неизвестен.
		monitor.lastCPU, monitor.lastAt = cpu, now
		return
	}
	// Доля от всей мощности машины: cpu-секунды на стендовую секунду,
	// нормированные на число ядер.
	instant := (cpu - monitor.lastCPU) / (elapsed.Seconds() * float64(monitor.numCPU))
	if instant < 0 {
		instant = 0 // часы/счётчики дёрнулись — пропускаем всплеск
	}
	if instant > 1 {
		instant = 1
	}
	monitor.usage = monitor.usage*(1-emaAlpha) + instant*emaAlpha
	monitor.lastCPU, monitor.lastAt = cpu, now
}

// Usage возвращает текущую EMA-долю CPU процесса (0..1) — для логов
// и тестов.
func (monitor *Monitor) Usage() float64 {
	monitor.mu.Lock()
	defer monitor.mu.Unlock()
	return monitor.usage
}
