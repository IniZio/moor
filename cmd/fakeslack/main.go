// Command fakeslack runs the fake Slack that the tests use as a process, so a portal can be driven by hand against it.
// It serves the Web API at the printed api address, the Socket Mode link apps.connections.open hands out, and, under
// /_fake/, the records as JSON and POSTs that send a mention, a message or a button press, redeliver an envelope or
// break the link. It never reaches the real Slack.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
)

func main() {
	var users []slacktest.User
	var channels []slacktest.Channel
	flag.Func("user", "id:name:email[:guest|:single|:connect]: a person of the workspace, repeatable", func(s string) error {
		u, err := parseUser(s)
		users = append(users, u)
		return err
	})
	flag.Func("channel", "id:name[:private|:shared]: a channel of the workspace, repeatable", func(s string) error {
		c, err := parseChannel(s)
		channels = append(channels, c)
		return err
	})
	scopes := flag.String("scopes", strings.Join(slacktest.DefaultScopes, ","), "the bot token's scopes, comma separated")
	resend := flag.Duration("resend-after", slacktest.DefaultResendAfter, "how long an envelope may stay unacknowledged before it is sent again; 0 never resends")
	flag.Parse()
	f := slacktest.New()
	defer f.Close()
	f.SetScopes(strings.Split(*scopes, ",")...)
	f.SetResendAfter(*resend)
	for _, u := range users {
		f.AddUser(u)
	}
	for _, c := range channels {
		f.AddChannel(c)
	}
	fmt.Printf("url=%s\napi=%s\nbot_token=%s\napp_token=%s\n", f.URL(), f.API(), slacktest.BotToken, slacktest.AppToken)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	<-ctx.Done()
}

// parseUser reads id:name:email with an optional last word: guest, single (a single-channel guest) or connect.
func parseUser(s string) (slacktest.User, error) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 4 || parts[0] == "" || parts[1] == "" {
		return slacktest.User{}, fmt.Errorf("%q is not id:name:email[:guest|:single|:connect]", s)
	}
	u := slacktest.User{ID: parts[0], Name: parts[1]}
	if len(parts) > 2 {
		u.Email = parts[2]
	}
	if len(parts) == 4 {
		switch parts[3] {
		case "guest":
			u.Guest = true
		case "single":
			u.SingleChannelGuest = true
		case "connect":
			u.Connect = true
		default:
			return slacktest.User{}, fmt.Errorf("%q: %q is not guest, single or connect", s, parts[3])
		}
	}
	return u, nil
}

// parseChannel reads id:name with an optional last word: private or shared (a Slack Connect channel).
func parseChannel(s string) (slacktest.Channel, error) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || parts[1] == "" {
		return slacktest.Channel{}, fmt.Errorf("%q is not id:name[:private|:shared]", s)
	}
	c := slacktest.Channel{ID: parts[0], Name: parts[1]}
	if len(parts) == 3 {
		switch parts[2] {
		case "private":
			c.Private = true
		case "shared":
			c.ExtShared = true
		default:
			return slacktest.Channel{}, fmt.Errorf("%q: %q is not private or shared", s, parts[2])
		}
	}
	return c, nil
}
