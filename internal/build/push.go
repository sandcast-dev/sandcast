package build

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/rhuss/sandcast/internal/redact"
)

// push pushes the final image. Its output joins build.log after the
// credential scan, so it passes through the same replacement first.
func (r *run) push(ctx context.Context) error {
	var out bytes.Buffer
	digest, err := r.Engine.Push(ctx, r.res.Image, &out)
	text, _ := redact.Replace(out.String())
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_, _ = fmt.Fprintf(r.log, "### sandcast push: %s\n%s", r.res.Image, text)
	_ = r.logFile.Sync()
	if err != nil {
		msg, _ := redact.Replace(err.Error())
		return fmt.Errorf("push %s: %s", r.res.Image, msg)
	}
	r.res.Pushed, r.res.Digest = true, digest
	return nil
}
