package runner

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// keepRefusedReply saves the reply of a finished worker that the run could not
// use, so that paid work can be read or passed to --apply-result. It writes
// even when transcript capture is off. A Question responder's short handoff is
// not paid work and may be private, so it is not kept.
func keepRefusedReply(stage spawnStage, reply string) {
	if reply == "" || stage.opts.EntityType == string(models.EntityTypeQuestion) || stage.opts.ProjectRoot == "" || stage.opts.RunID == "" {
		return
	}
	rel := filepath.Join(".shark", "runs", stage.opts.RunID, stage.key,
		fmt.Sprintf("%d-%s.refused-reply.txt", stage.stageN, stage.status))
	abs := filepath.Join(stage.opts.ProjectRoot, rel)
	err := os.MkdirAll(filepath.Dir(abs), transcriptDirMode)
	if err == nil {
		err = os.WriteFile(abs, []byte(reply), 0o600)
	}
	if err != nil {
		slog.Warn("run.refused_reply.write_failed", "entity_key", stage.key, "error", err.Error())
		return
	}
	stage.result.RefusedReplyPath = rel
	slog.Warn("run.refused_reply.kept", "entity_key", stage.key, "path", rel)
}
