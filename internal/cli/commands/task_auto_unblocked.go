package commands

import (
	"fmt"
	"github.com/jwwelbor/shark-task-manager/internal/cli"
)

func displayAutoUnblockedTasks(keys []string) {
	if len(keys) == 0 {
		return
	}
	cli.Info(fmt.Sprintf("Auto-unblocked %d dependent task(s):", len(keys)))
	for _, key := range keys {
		cli.Info(fmt.Sprintf("  - %s", key))
	}
}
