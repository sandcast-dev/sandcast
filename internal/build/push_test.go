package build

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine/enginetest"
)

const pushImage = "localhost/demo:latest"

// pushWith pushes through a test engine whose push runs f and returns the
// log, the result and the error.
func pushWith(t *testing.T, progress io.Writer, f func(l *Log, out io.Writer) (string, error)) (*Log, *Result, error) {
	t.Helper()
	l := openTestLog(t, t.TempDir(), progress)
	l.Phase(PhaseOutputs, "x")
	eng := &enginetest.Fake{PushFunc: func(_ string, out io.Writer) (string, error) { return f(l, out) }}
	res := &Result{Image: pushImage, BuildLog: l.Path()}
	var err error
	res.imageID, err = eng.ImageID(context.Background(), pushImage)
	require.NoError(t, err)
	err = Push(context.Background(), eng, l, res)
	return l, res, err
}

func write(t *testing.T, w io.Writer, s string) {
	t.Helper()
	_, err := io.WriteString(w, s)
	require.NoError(t, err)
}

func TestPushStreamsRedactedLines(t *testing.T) {
	const start = "### sandcast scan outputs: x\n### sandcast push: " + pushImage + "\n"
	token := "ghp_" + strings.Repeat("p", 36)
	var progress strings.Builder
	l, res, err := pushWith(t, &progress, func(l *Log, out io.Writer) (string, error) {
		assert.Equal(t, start, readLog(t, l), "the marker is there before the push starts")
		write(t, out, "Copying blob 1\rCopy")
		assert.Equal(t, start+"Copying blob 1\n", readLog(t, l), "a complete line is readable while the push runs")
		write(t, out, "ing blob 2 with "+token[:20])
		write(t, out, token[20:]+"\n-----BEGIN PRIVATE KEY-----\nMIIfake\n")
		assert.Equal(t, start+"Copying blob 1\nCopying blob 2 with ${SANDCAST_SECRET_1}\n", readLog(t, l), "an open key block is held back")
		write(t, out, "-----END PRIVATE KEY-----\nlast")
		return "sha256:abc", nil
	})
	require.NoError(t, err)
	assert.True(t, res.Pushed)
	assert.Equal(t, "sha256:abc", res.Digest)
	assert.Empty(t, res.Notices)
	want := start + "Copying blob 1\nCopying blob 2 with ${SANDCAST_SECRET_1}\n${SANDCAST_SECRET_2}\nlast\n"
	assert.Equal(t, want, readLog(t, l))
	assert.Equal(t, want, progress.String(), "the console gets the same redacted lines")
}

const splitSecret = "aB3dE5gH7jK9mN1pQ3sT5vX7"

func pushSplitSecret(_ *Log, out io.Writer) (string, error) {
	_, err := io.WriteString(out, "Bearer ghp_"+strings.Repeat("q", 36)+"\ntoken = os.environ.get(\"TOK\",\n  \""+splitSecret+"\")\ndone\n")
	return "", err
}

// A credential that is recognizable only across several lines is gone once
// the push has ended, and its placeholder is not one of another secret.
func TestPushReplacesSecretsAcrossLines(t *testing.T) {
	l, res, err := pushWith(t, nil, pushSplitSecret)
	require.NoError(t, err)
	assert.True(t, res.Pushed)
	assert.Empty(t, res.Notices)
	assert.Equal(t, "### sandcast scan outputs: x\n### sandcast push: "+pushImage+
		"\nBearer ${SANDCAST_SECRET_1}\ntoken = os.environ.get(\"TOK\",\n  \"${SANDCAST_SECRET_2}\")\ndone\n", readLog(t, l))
	l.Finish(context.Background(), nil)
	assert.True(t, strings.HasSuffix(readLog(t, l), "done\n### sandcast done: succeeded\n"), "the log goes on after the rewritten section")
}

func TestPushFailureCarriesTheRedactedTail(t *testing.T) {
	token := "ghp_" + strings.Repeat("r", 36)
	l, res, err := pushWith(t, nil, func(_ *Log, out io.Writer) (string, error) {
		write(t, out, "1\n2\n3\n4\n5\nunauthorized for "+token+"\n")
		return "", errors.New("podman push: exit status 125 " + token)
	})
	require.Error(t, err)
	assert.EqualError(t, err, "push "+pushImage+": podman push: exit status 125 ${SANDCAST_SECRET_1}: 2\n3\n4\n5\nunauthorized for ${SANDCAST_SECRET_1}")
	assert.False(t, res.Pushed)
	assert.Contains(t, readLog(t, l), "unauthorized for ${SANDCAST_SECRET_1}\n")
}

// A failed push is checked as a whole too, and its error quotes the lines
// after that check, also when they no longer show why one holds a credential.
func TestPushFailureHidesSecretsAcrossLines(t *testing.T) {
	for name, more := range map[string]string{"with its context": "", "without its context": "2\n3\n4\n"} {
		l, res, err := pushWith(t, nil, func(l *Log, out io.Writer) (string, error) {
			_, _ = pushSplitSecret(l, out)
			write(t, out, more)
			return "", errors.New("denied")
		})
		require.ErrorContains(t, err, "denied", name)
		assert.Contains(t, err.Error(), "\"${SANDCAST_SECRET_2}\")\ndone", name)
		assert.NotContains(t, err.Error(), splitSecret, name)
		assert.NotContains(t, readLog(t, l), splitSecret, name)
		assert.False(t, res.Pushed, name)
	}
}

// A log that cannot be written does not stop the push or fail the build.
func TestPushReportsAWriteError(t *testing.T) {
	_, res, err := pushWith(t, nil, func(l *Log, out io.Writer) (string, error) {
		l.out = errWriter{}
		write(t, out, "one\n")
		l.out = l.file
		write(t, out, "two\n")
		return "", nil
	})
	require.NoError(t, err)
	assert.True(t, res.Pushed)
	assert.Equal(t, []string{"build-log: push: the output could not be written: closed"}, res.Notices)
}

// When the section with a credential cannot be replaced, the log is removed;
// when that fails too, the push counts but the build fails.
func TestPushRemovesALogItCannotRewrite(t *testing.T) {
	readOnly := func(t *testing.T, l *Log) {
		f, err := os.Open(l.path)
		require.NoError(t, err)
		t.Cleanup(func() { _ = f.Close() })
		l.file = f
	}
	l, res, err := pushWith(t, nil, func(l *Log, out io.Writer) (string, error) {
		readOnly(t, l)
		return pushSplitSecret(l, out)
	})
	require.NoError(t, err)
	assert.True(t, res.Pushed)
	assert.NoFileExists(t, l.Path())
	assert.Empty(t, res.BuildLog, "the report names no log that is gone")
	require.Len(t, res.Notices, 1)
	assert.Contains(t, res.Notices[0], "build-log: push: the log was removed, because a credential in the push output could not be replaced: ")

	if os.Getuid() == 0 {
		t.Skip("root can remove the file from a read-only directory")
	}
	dir := ""
	l, res, err = pushWith(t, nil, func(l *Log, out io.Writer) (string, error) {
		readOnly(t, l)
		dir = strings.TrimSuffix(l.path, "/"+BuildLogName)
		require.NoError(t, os.Chmod(dir, 0o555))
		return pushSplitSecret(l, out)
	})
	defer func() { _ = os.Chmod(dir, 0o755) }()
	require.Error(t, err)
	assert.ErrorContains(t, err, l.Path()+" holds a credential of the push output and could not be removed")
	assert.NotContains(t, err.Error(), splitSecret)
	assert.True(t, res.Pushed, "the image was pushed all the same")
}

// When the log has lost lines or could not be checked, the error of a failed
// push quotes no output: a credential could show only with the lines that
// are missing.
func TestPushFailureQuotesNothingUnchecked(t *testing.T) {
	_, res, err := pushWith(t, nil, func(l *Log, out io.Writer) (string, error) {
		write(t, out, "Bearer x\n")
		l.out = errWriter{}
		write(t, out, "token = os.environ.get(\"TOK\",\n")
		l.out = l.file
		write(t, out, "  \""+splitSecret+"\")\ndone\n")
		return "", errors.New("denied")
	})
	assert.EqualError(t, err, "push "+pushImage+": denied")
	assert.False(t, res.Pushed)
	assert.Equal(t, []string{"build-log: push: the output could not be written: closed"}, res.Notices)

	l, res, err := pushWith(t, nil, func(l *Log, out io.Writer) (string, error) {
		f, err := os.Open(l.path)
		require.NoError(t, err)
		t.Cleanup(func() { _ = f.Close() })
		l.file = f
		_, _ = pushSplitSecret(l, out)
		return "", errors.New("denied")
	})
	assert.EqualError(t, err, "push "+pushImage+": denied")
	assert.False(t, res.Pushed)
	assert.NoFileExists(t, l.Path())
	assert.Empty(t, res.BuildLog)
}

// The tag must still name the image that was scanned and verified.
func TestPushRefusesAMovedTag(t *testing.T) {
	l := openTestLog(t, t.TempDir(), nil)
	eng := &enginetest.Fake{ImageIDs: map[string]string{pushImage: "sha256:other"}}
	res := &Result{Image: pushImage, BuildLog: l.Path(), imageID: "sha256:built"}
	err := Push(context.Background(), eng, l, res)
	require.ErrorContains(t, err, "another build replaced it; nothing was pushed")
	assert.False(t, res.Pushed)
	assert.Zero(t, eng.CountOp("push"))
	res.imageID = ""
	res.imageIDErr = errors.New("storage is locked for " + plantedToken)
	require.ErrorContains(t, Push(context.Background(), eng, l, res), "the ID of the built image is not known, so the tag cannot be checked; nothing was pushed, build again: storage is locked for ${SANDCAST_SECRET_1}")
	res.imageID = "sha256:other"
	eng.ImageIDErr = map[string]error{pushImage: errors.New("connection lost " + plantedToken)}
	require.ErrorContains(t, Push(context.Background(), eng, l, res), "connection lost ${SANDCAST_SECRET_1}")
	assert.False(t, res.Pushed)
	eng.ImageIDErr = nil
	assert.Zero(t, eng.CountOp("push"), "no push without the check")
	res.imageID = "sha256:other"
	require.NoError(t, Push(context.Background(), eng, l, res))
	assert.True(t, res.Pushed)
}
