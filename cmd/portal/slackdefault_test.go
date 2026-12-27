package main

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// specOf is what a replica reads of a repository's settings: the stored text when the rig keeps specs, and else the
// slack key slackChannels holds, marked default for the repositories in r.marked.
func (r *slackRig) specOf(db *store.Store) func(context.Context, domain.SettingsRepo) (domain.RepoSpec, error) {
	stored := latestSpec(db)
	return func(ctx context.Context, sr domain.SettingsRepo) (domain.RepoSpec, error) {
		repo, _ := sr.Repo()
		switch {
		case r.broken[repo]:
			return domain.RepoSpec{}, errBadSettings
		case r.stored:
			return stored(ctx, sr)
		}
		return domain.RepoSpec{Slack: domain.SlackKey{Channel: slackChannels[repo], Default: r.marked[repo]}}, nil
	}
}

const askCard = "Which repository, Kai?"

// markedRig is a rig with cards whose #both channel is named by shop-api and shop-docs, with the repositories in marked
// the default of it.
func markedRig(t *testing.T, marked ...domain.Repo) *slackRig {
	t.Helper()
	r := cardRig(t)
	r.marked = map[domain.Repo]bool{}
	for _, m := range marked {
		r.marked[m] = true
	}
	return r
}

func TestAMentionInAChannelTwoRepositoriesNameStartsOnTheMarkedOneWithNoCard(t *testing.T) {
	t.Parallel()
	r := markedRig(t, slackDocs)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	th, found := p.thread(t, bothChan+"/"+root.TS)
	if !found || th.Task == "" {
		t.Fatalf("thread %+v %v, want its task started", th, found)
	}
	if got, err := p.db.Load(context.Background(), th.Task); err != nil || got.Repo != slackDocs {
		t.Fatalf("task on %v (%v), want shop-docs, the channel's default", got.Repo, err)
	}
	posted := r.bots()
	if len(posted) != 1 || strings.Contains(posted[0].Text, askCard) || !strings.HasPrefix(posted[0].Text, "*shop-docs* · Fix the login copy") {
		t.Errorf("posted %+v, want the one status that names shop-docs and no card asking which", posted)
	}
}

func TestAChannelWithTwoMarkedRepositoriesAsksAmongItsRepositories(t *testing.T) {
	t.Parallel()
	r := markedRig(t, slackAPI, slackDocs)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, bothChan+"/"+root.TS)
	posted := r.bots()
	if th.Task != "" || len(posted) != 1 || posted[0].Text != askCard {
		t.Fatalf("task %q, posted %+v, want the card and no task", th.Task, posted)
	}
	if !strings.Contains(posted[0].Blocks, "shop-api") || !strings.Contains(posted[0].Blocks, "shop-docs") || strings.Contains(posted[0].Blocks, "shop-web") {
		t.Errorf("the card offers %s, want shop-api and shop-docs, the channel's two", posted[0].Blocks)
	}
}

func TestAChannelWithNoMarkAsksAsItDid(t *testing.T) {
	t.Parallel()
	r := markedRig(t)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, bothChan+"/"+root.TS)
	if posted := r.bots(); th.Task != "" || len(posted) != 1 || posted[0].Text != askCard {
		t.Errorf("task %q, posted %+v, want the card and no task", th.Task, posted)
	}
}

func TestAChannelWithOneRepositoryAndNoMarkStartsOnItAsItDid(t *testing.T) {
	t.Parallel()
	r := markedRig(t)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	if th, _ := p.thread(t, shopChan+"/"+root.TS); th.Task == "" {
		t.Errorf("thread %+v, want its task started on shop-web", th)
	}
}

func TestALineThatNamesTheOtherRepositoryStartsThereThoughTheChannelHasADefault(t *testing.T) {
	t.Parallel()
	r := markedRig(t, slackDocs)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: "shop-api " + slackLine})
	th, _ := p.thread(t, bothChan+"/"+root.TS)
	got, err := p.db.Load(context.Background(), th.Task)
	if err != nil || got.Repo != slackAPI || domain.PromptText(got.Prompt) != slackLine {
		t.Errorf("task on %v asked %q (%v), want shop-api with the prompt after its name", got.Repo, domain.PromptText(got.Prompt), err)
	}
	if posted := r.bots(); len(posted) != 1 || !strings.HasPrefix(posted[0].Text, "*shop-api* · ") {
		t.Errorf("posted %+v, want the one status that names shop-api", posted)
	}
}

// A saved task that notifies slack posts to the channel of the repository's slack key, written either way.
func TestNotifyPostsGoToTheChannelOfEitherFormOfTheSlackKey(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{"text": "slack: C0HKFC\n", "mapping": "slack: {channel: C0HKFC, default: true}\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newAnnounceSetup(t)
			s.channel = channelFromText(t, text)
			task := sweepTask("41", 1, domain.Done)
			s.run(&task, reportHead+viteRow)
			if err := s.ended(t, task); err != nil {
				t.Fatal(err)
			}
			if posts := s.slack.got(); len(posts) != 1 || posts[0].Body.Channel != "C0HKFC" {
				t.Errorf("posts %+v, want one in C0HKFC", posts)
			}
		})
	}
}

// channelFromText is the channel the announcer reads from the text of hkfc's settings.
func channelFromText(t *testing.T, text string) string {
	t.Helper()
	spec := func(context.Context, domain.SettingsRepo) (domain.RepoSpec, error) {
		return parseSpec(domain.SettingsVersion{N: 1, Text: text})
	}
	channel, err := channelOf(spec)(context.Background(), domain.RepoSettings(hkfc))
	if err != nil {
		t.Fatal(err)
	}
	return channel
}
