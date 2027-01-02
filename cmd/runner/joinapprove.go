package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

type hostApproval struct {
	DeviceCode string `json:"device_code"`
	Address    string `json:"verification_uri_complete"`
	Interval   int    `json:"interval"`
}

// approved is what the portal hands a host once it is approved: the join's id and one-time token, and the operator's
// runner flags. The portal's key file name is left out, as the key goes to this host's data folder.
type approved struct {
	ID    string   `json:"id"`
	Token string   `json:"token"`
	Args  []string `json:"args"`
}

const maxApprovalName = 60

// approveHost asks the portal to add this host, waits until the person approves it in the browser, and gives the
// join's options as if they had been typed. It reads no stdin, as join.sh is piped to sh.
func approveHost(ctx context.Context, o joinOptions, args []string, out io.Writer) (joinOptions, error) {
	name := []rune(fmt.Sprintf("%s (%s, %d processors)", o.name, runtime.GOARCH, runtime.NumCPU()))
	name = name[:min(len(name), maxApprovalName)]
	var a hostApproval
	if _, err := postJSON(ctx, o.portal+"/signin/device", map[string]string{"name": string(name), "for": "host"}, &a); err != nil {
		return o, fmt.Errorf("not joined: the portal at %s did not take the request to add this host: %w", o.portal, err)
	}
	if err := say(out, "Open %s and approve to add this host.\n", a.Address); err != nil {
		return o, err
	}
	var got approved
	for {
		status, err := postJSON(ctx, o.portal+"/signin/device/token", map[string]string{"device_code": a.DeviceCode, "for": "host"}, &got)
		if err != nil {
			return o, fmt.Errorf("not joined: %w", err)
		}
		if status == http.StatusOK {
			break
		}
		select {
		case <-ctx.Done():
			return o, fmt.Errorf("not joined: %w", ctx.Err())
		case <-time.After(time.Duration(a.Interval) * time.Second):
		}
	}
	dir, err := hostData(got.ID)
	if err != nil {
		return o, err
	}
	typed := append([]string{"-id", got.ID, "-token", got.Token, "-key", filepath.Join(dir, "runner.key")}, got.Args...)
	return parseJoin(append(typed, args...))
}

// dataHome is the folder that holds one folder per host this user joined by approval, named by the host's id.
func dataHome() (string, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("the runner's data folder: %w", err)
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "moor-runner"), nil
}

// hostData is the folder this user keeps the runner of host id in, made readable by this user alone.
func hostData(id string) (string, error) {
	home, err := dataHome()
	if err != nil {
		return "", err
	}
	if !idRE.MatchString(id) {
		return "", fmt.Errorf("host id %q cannot name a folder", id)
	}
	dir := filepath.Join(home, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("the runner's data folder: %w", err)
	}
	return dir, nil
}

// joinedHost is the id and key file of the one host this user joined by approval, for a runner started without -id
// and -key, such as the chart's after its join init container approved it.
func joinedHost() (id, keyFile string, err error) {
	home, err := dataHome()
	if err != nil {
		return "", "", err
	}
	keys, _ := filepath.Glob(filepath.Join(home, "*", "runner.key"))
	if len(keys) != 1 {
		return "", "", fmt.Errorf("-portal, -id and -key are required: %s holds %d joined hosts, not one", home, len(keys))
	}
	return filepath.Base(filepath.Dir(keys[0])), keys[0], nil
}

// postJSON sends body and reads a 200 answer into out. 202 is the portal still waiting; any other status is its refusal.
func postJSON(ctx context.Context, url string, body, out any) (int, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<14)).Decode(out); err != nil {
			return 0, fmt.Errorf("the portal's answer: %w", err)
		}
		return http.StatusOK, nil
	case http.StatusAccepted:
		return http.StatusAccepted, nil
	}
	var refused struct{ Error string }
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<10)).Decode(&refused) != nil || refused.Error == "" {
		return resp.StatusCode, errors.New(resp.Status)
	}
	return resp.StatusCode, errors.New(refused.Error)
}
