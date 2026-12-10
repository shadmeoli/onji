// Package process lists and stops processes on a remote host over SSH.
package process

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"strconv"

	"onji/internal/ssh"
)

// Prelude is shared by the remote process and listening-service inspectors.
//
//go:embed common.py
var Prelude string

//go:embed list.py
var listScript string

//go:embed terminate.py
var signalScript string

// Info describes a remote process. Identity tells it apart from a later
// process that reuses the same PID.
type Info struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	Identity string `json:"identity"`
	UID      int    `json:"uid"`
}

// List returns the remote processes owned by the SSH user. It fails if there
// are more than limit.
func List(ctx context.Context, r ssh.Runner, limit int) ([]Info, error) {
	b, err := ssh.Python(ctx, r, Prelude+"\n"+listScript, strconv.Itoa(limit))
	if err != nil {
		return nil, err
	}
	var result []Info
	if err := json.Unmarshal(b, &result); err != nil {
		return nil, err
	}
	if len(result) > limit {
		return nil, errors.New("remote process limit exceeded")
	}
	return result, nil
}

// Signal sends action (TERM or KILL) to remote process pid, but only if it
// still has the given identity and is owned by the SSH user.
func Signal(ctx context.Context, r ssh.Runner, pid int, identity, action string) error {
	if pid <= 1 || identity == "" || len(identity) > 128 || (action != "TERM" && action != "KILL") {
		return errors.New("valid PID, identity, and TERM or KILL signal required")
	}
	_, err := ssh.Python(ctx, r, Prelude+"\n"+signalScript, strconv.Itoa(pid), identity, action)
	return err
}
