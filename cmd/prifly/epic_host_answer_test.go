package main

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

func TestEpicAdapterRechecksJustBeforeSending(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		current bool
		want    byte
	}{
		{name: "current question", current: true, want: 1},
		{name: "closed question", want: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, "sh", "-c", `printf '\001' >&3 && dd bs=1 count=1 <&3 2>/dev/null`)
			child.Env = child.Environ()
			var output bytes.Buffer
			child.Stdout = &output
			calls := 0
			err := runWithEpicAnswerCheck(ctx, child, "PRIFLY_EPIC_MONITOR_CHECK_FD=", func(context.Context) (bool, error) {
				calls++
				return test.current, nil
			})
			if err != nil || calls != 1 || !bytes.Equal(output.Bytes(), []byte{test.want}) {
				t.Fatalf("check calls: %d, reply: %v, error: %v", calls, output.Bytes(), err)
			}
		})
	}
}

func TestEpicAdapterWithoutSendCheckCanStillReadAnswers(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, "sh", "-c", "exit 0")
	child.Env = child.Environ()
	err := runWithEpicAnswerCheck(ctx, child, "PRIFLY_EPIC_MONITOR_CHECK_FD=", func(context.Context) (bool, error) {
		return false, errors.New("unexpected check")
	})
	if err != nil {
		t.Fatal(err)
	}
}
