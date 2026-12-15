package chat

import (
	"context"
	"log"
	"time"

	"apis.iuqt/internal/modules/chat/service"
)

// StartPinSweeper periodically removes expired conversation pins and notifies via callback.
func StartPinSweeper(ctx context.Context, svc *service.Service, every time.Duration, onExpire func([]service.PinMessageResult)) {
	if svc == nil {
		return
	}
	if every <= 0 {
		every = 30 * time.Second
	}
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				results, err := svc.SweepExpiredPins(context.Background())
				if err != nil {
					log.Printf("pin sweeper: %v", err)
					continue
				}
				if len(results) == 0 {
					continue
				}
				log.Printf("pin sweeper: expired %d pin(s)", len(results))
				if onExpire != nil {
					onExpire(results)
				}
			}
		}
	}()
}
