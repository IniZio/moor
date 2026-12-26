package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func warmState(ws domain.WarmState) wire.WarmState {
	return wire.WarmState{Key: ws.Key, Image: ws.Image, Volume: ws.Volume, BuiltAt: ws.BuiltAt, Commit: ws.Commit, ImageBytes: ws.ImageBytes}
}

func envVars(in []wire.EnvVar) []domain.EnvVar {
	var out []domain.EnvVar
	for _, v := range in {
		out = append(out, domain.EnvVar{Name: v.Name, Value: v.Value})
	}
	return out
}

func (h host) Setup(ctx context.Context, s runner.Setup, tail func(string)) (runner.SetupDone, error) {
	done, err := h.d.RunSetup(ctx, docker.SetupRun{Task: domain.TaskID(s.Task), Box: boxOf(s.Box), Dir: s.Dir, Line: s.Line, Clean: s.Clean, Skip: s.Skip}, tail)
	if err != nil {
		return runner.SetupDone{}, fmt.Errorf("in the Box: %w", err)
	}
	return runner.SetupDone{PutBack: done.PutBack, Output: done.Output}, nil
}

func (h host) SetupInputs(ctx context.Context, task string, box domain.BoxName, dir string) (runner.SetupInputs, error) {
	s, err := h.d.SetupState(ctx, domain.TaskID(task), boxOf(box), dir)
	if err != nil {
		return runner.SetupInputs{}, fmt.Errorf("in the Box: %w", err)
	}
	return runner.SetupInputs{Started: s.Started, Skipped: s.Skipped, Warm: s.Warm, Built: s.Built, Files: s.Files, Settings: s.Settings}, nil
}

func (h host) SaveWarm(ctx context.Context, s wire.WarmSave) (wire.WarmState, error) {
	ws, err := h.d.SaveWarm(ctx, docker.WarmSave{Key: s.Key, Box: keyOf(s.Fence), Dir: s.Dir, EtcHosts: etcHosts(s.EtcHosts)})
	if err != nil {
		return wire.WarmState{}, fmt.Errorf("save the Box: %w", err)
	}
	return warmState(ws), nil
}

func (h host) CheckWarm(ctx context.Context, c runner.WarmCheck) (wire.WarmCheckReply, error) {
	s := c.Spec
	in := docker.WarmBuild{
		Key: c.Key, Task: domain.TaskID(c.Task), Setup: s.Setup, Portal: s.Proxies.Portal, BoxToken: s.Proxies.BoxToken,
		Checkout: docker.Checkout{URL: c.URL, Host: s.Repo.Host, Ref: s.Ref, Commit: s.Commit, Dir: s.Dir, Mirror: domain.Repo{Host: domain.RepoHost(s.Repo.Host), Path: domain.RepoPath(s.Repo.Path)}},
		GitCache: c.GitCache.Limits, GitCacheWait: c.GitCache.Wait, BoxEnv: envVars(s.BoxEnv), EtcHosts: etcHosts(s.EtcHosts),
	}
	if s.Images != nil {
		in.Images = images(*s.Images)
	}
	got, err := h.d.CheckWarm(ctx, in)
	if err != nil {
		return wire.WarmCheckReply{}, fmt.Errorf("check the saved state: %w", err)
	}
	return wire.WarmCheckReply{Output: got.Output, SetupFailed: got.SetupFailed}, nil
}
