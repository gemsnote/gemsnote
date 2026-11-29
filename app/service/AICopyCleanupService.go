package service

import (
	"context"
	"time"

	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/internal/notefiles"
	"github.com/revel/revel"
)

// Files are owned by the Web service. The model worker requires neither a
// files mount nor permission to copy/delete attachments. Cleanup remains active
// with AI disabled so an interrupted copy does not require model credentials.
func StartAICopyCleanup(root string) {
	store, ok := db.AICleanupTasks()
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	revel.OnAppStop(cancel)
	go func() {
		poll := func() {
			cleanup, stop := context.WithTimeout(ctx, 5*time.Second)
			defer stop()
			err := store.CleanupCopyFiles(cleanup, func(owner, id string) error {
				return notefiles.RemovePreparedCopy(root, owner, id)
			})
			if err != nil && ctx.Err() == nil {
				revel.AppLog.Warn("AI prepared attachment cleanup will retry")
			}
		}
		poll()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				poll()
			}
		}
	}()
}
