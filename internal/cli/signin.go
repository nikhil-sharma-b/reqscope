package cli

import (
	"context"
	"os"
	"os/signal"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
)

// signInCommand reports, renews and forgets an environment's sign-in. Setting
// one up, with the person's details, happens only in the TUI.
func signInCommand(o options) (any, error) {
	action := o.args[1]
	if len(o.args) != 2 || o.input != "" || o.preview || o.env == "" {
		return nil, project.Fail("invalid_input", "signin status|run|out takes --env and no input or preview")
	}
	root, err := rootPath(o)
	if err != nil {
		return nil, err
	}
	switch action {
	case "status":
		return o.credentials.SignInStatus(root, o.env)
	case "run":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return o.credentials.SignInAgain(ctx, root, o.env, false)
	case "out":
		if err := o.credentials.SignOut(root, o.env); err != nil {
			return nil, err
		}
		return o.credentials.SignInStatus(root, o.env)
	case "setup", "set", "create", "update":
		return nil, project.Fail("access_denied", "sign-in details are set up interactively in the TUI")
	}
	return nil, project.Fail("invalid_input", "unknown signin operation; use status, run or out")
}
