package syncer

import (
	"context"
	"github.com/google/uuid"
)

// Subscribe подписывает SSE-соединение на уведомления об изменениях
// пользователя. Канал буферизован (1): если клиент ещё обрабатывает
// предыдущее уведомление, новое схлопывается — pull всё равно заберёт
// все записи журнала от своего курсора. unsubscribe обязателен при закрытии.
func (service *Service) Subscribe(userID uuid.UUID) (<-chan struct{}, func()) {
	service.eventsMu.Lock()
	defer service.eventsMu.Unlock()

	service.eventsNextID++
	id := service.eventsNextID
	ch := make(chan struct{}, 1)
	if service.eventSubscribers == nil {
		service.eventSubscribers = make(map[int64]eventSubscriber)
	}
	service.eventSubscribers[id] = eventSubscriber{userID: userID, ch: ch}

	return ch, func() {
		service.eventsMu.Lock()
		defer service.eventsMu.Unlock()
		if sub, ok := service.eventSubscribers[id]; ok {
			delete(service.eventSubscribers, id)
			close(sub.ch)
		}
	}
}

// Notify будит SSE-подписчиков пользователя после коммита изменений.
// Вызывается из readingsqlite и userssqlite (REST, sync push, фоновые задачи).
func (service *Service) Notify(userID uuid.UUID) {
	service.eventsMu.Lock()
	defer service.eventsMu.Unlock()
	for _, sub := range service.eventSubscribers {
		if sub.userID == userID {
			select {
			case sub.ch <- struct{}{}:
			default:
			}
		}
	}
}

// CurrentSeq возвращает текущую позицию журнала пользователя (для события
// ready при подключении SSE, чтобы клиент сразу сверил свой курсор).
func (service *Service) CurrentSeq(ctx context.Context, userID uuid.UUID) (int64, error) {
	return service.store.LastSeq(ctx, userID)
}
