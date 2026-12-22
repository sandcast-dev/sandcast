package build

import (
	"bytes"
	"context"
	"fmt"
	"io"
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
	r.Log.Phase(PhasePush, r.res.Image)
	_, _ = io.WriteString(r.Log, text)
	_ = r.Log.file.Sync()
	if err != nil {
		msg, _ := redact.Replace(err.Error())
		return fmt.Errorf("push %s: %s", r.res.Image, msg)
	}
	r.res.Pushed, r.res.Digest = true, digest
	return nil
}
