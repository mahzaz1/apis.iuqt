package live

import (
	"context"
	"log"
	"time"

	"apis.iuqt/internal/modules/live/service"
)

// StartRingSweeper periodically marks expired ringing calls as missed.
func StartRingSweeper(ctx context.Context, svc *service.Service, every time.Duration) {
	if svc == nil {
		return
	}
	if every <= 0 {
		every = 5 * time.Second
	}
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				n, err := svc.SweepMissedCalls(context.Background())
				if err != nil {
					log.Printf("call ring sweeper: %v", err)
					continue
				}
				if n > 0 {
					log.Printf("call ring sweeper: marked %d missed", n)
				}
			}
		}
	}()
}
