package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/redact"
)

// Push pushes the image of res and records the outcome in res. The output of
// the engine reaches log line by line while the push runs, redacted before
// it is written, because the credential scan of the build outputs is over by
// then. When the push has ended, its section of the log is checked as a
// whole for credentials that a single line does not show.
//
// A log that cannot be written does not fail the push; res.Notices says so.
func Push(ctx context.Context, eng engine.Engine, log *Log, res *Result) error {
	log.Phase(PhasePush, res.Image)
	if err := unmoved(ctx, eng, res); err != nil {
		return err
	}
	start, err := log.size()
	if err != nil {
		return fmt.Errorf("push %s: read build log: %w", res.Image, err)
	}
	secrets := redact.NewReplacer(1)
	out := redact.NewLineWriter(secrets, log)
	digest, pushErr := eng.Push(ctx, res.Image, out)
	werr := out.Close()
	if werr != nil {
		res.notice("the output could not be written: " + werr.Error())
	}
	section, err := log.redactFrom(start, secrets)
	if pushErr == nil {
		res.Pushed, res.Digest = true, digest
	} else {
		// The error quotes the end of the checked section. One line does not
		// show every credential, so nothing is quoted when the section could
		// not be checked or has lost lines.
		var tail []string
		if err == nil && werr == nil {
			tail = redact.Tail(section)
		}
		msg, _ := secrets.Replace(pushErr.Error())
		if len(tail) > 0 {
			msg += ": " + strings.Join(tail, "\n")
		}
		pushErr = fmt.Errorf("push %s: %s", res.Image, msg)
	}
	if err != nil {
		if rerr := os.Remove(log.Path()); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return errors.Join(pushErr, fmt.Errorf("%s holds a credential of the push output and could not be removed; remove it by hand: %w", log.Path(), rerr))
		}
		res.BuildLog = ""
		res.notice("the log was removed, because a credential in the push output could not be replaced: " + err.Error())
	}
	return pushErr
}

// unmoved fails when the tag of res names another image than the one this
// build made, scanned and verified: a build in another directory can use the
// same tag. It also fails when the engine did not tell the ID of either.
func unmoved(ctx context.Context, eng engine.Engine, res *Result) error {
	if res.imageID == "" {
		err := res.imageIDErr
		if err == nil {
			err = errors.New("the engine reported none")
		}
		return fmt.Errorf("push %s: the ID of the built image is not known, so the tag cannot be checked; nothing was pushed, build again: %s", res.Image, hideSecrets(err.Error()))
	}
	id, err := eng.ImageID(ctx, res.Image)
	if err != nil {
		return fmt.Errorf("push %s: %s", res.Image, hideSecrets(err.Error()))
	}
	if id != res.imageID {
		return fmt.Errorf("push %s: the tag names another image than the one this build made, so another build replaced it; nothing was pushed, build again", res.Image)
	}
	return nil
}

// notice adds a build-log notice about the push.
func (r *Result) notice(message string) {
	r.Notices = append(r.Notices, plan.Notice(plan.NoticeBuildLog, string(PhasePush), message))
}

// size returns the current size of the log file.
func (l *Log) size() (int64, error) {
	fi, err := l.file.Stat()
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// redactFrom scans the log from offset start on and, on a finding, replaces
// that part by its redacted form. The credential leaves the file before the
// new text is written, so no reader ever sees it afterwards. It returns the
// part as it is in the file now. An error means that it may still hold a
// credential.
func (l *Log) redactFrom(start int64, secrets *redact.Replacer) (string, error) {
	end, err := l.size()
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.NewSectionReader(l.file, start, end-start))
	if err != nil {
		return "", err
	}
	text, hits := secrets.Replace(string(data))
	if len(hits) == 0 {
		return text, nil
	}
	if len(redact.Scan(text)) > 0 {
		return "", errors.New("the replaced text still looks like a credential")
	}
	if err := l.file.Truncate(start); err != nil {
		return "", err
	}
	if _, err := l.file.Seek(start, io.SeekStart); err != nil {
		return "", err
	}
	if _, err := io.WriteString(l.file, text); err != nil {
		return "", err
	}
	return text, l.file.Sync()
}
