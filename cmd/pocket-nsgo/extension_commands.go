package main

import (
	"context"
	"strings"

	"github.com/frostyard/pocket/internal/pocket"
)

// Extensions' slash commands (the hello's ExtensionCommands, such as
// pi-pocket-team's /team-shift) run as the server runs them: by their id,
// through POST /api/c/:id/extension-commands, as the web app's
// extensionCommand action does (web/commands.js). They never reach Pi as
// a message. A prompt template of the same name keeps the name, as in the
// web app.

// extensionCommand is the extension command a /name runs, or nil.
func (a *App) extensionCommand(name string) *pocket.ExtensionCommand {
	if a.hello == nil {
		return nil
	}
	name = strings.ToLower(strings.TrimPrefix(name, "/"))
	for _, p := range a.composer.prompts {
		if strings.EqualFold(p.Name, name) {
			return nil
		}
	}
	for i, x := range a.hello.Server.ExtensionCommands {
		if strings.EqualFold(x.Name, name) {
			return &a.hello.Server.ExtensionCommands[i]
		}
	}
	return nil
}

// runExtensionCommand runs text, "/name args", when it names an extension
// command, and reports whether it did. A failure puts the text back in the
// composer.
func (a *App) runExtensionCommand(text string) bool {
	name, args, _ := strings.Cut(text, " ")
	x := a.extensionCommand(name)
	if x == nil {
		return false
	}
	id := a.current
	commandID := x.ID
	args = strings.TrimSpace(args)
	reqID := newRequestID()
	a.console.Add(levelCommand, "send", truncate(firstLine(text), 120))
	a.request("Running /"+x.Name, func(ctx context.Context, c *pocket.Client) error {
		_, err := c.RunExtensionCommand(ctx, id, commandID, args, reqID)
		return err
	}, func(err error) {
		if err != nil {
			a.composer.restoreDraft(id, text, nil)
		}
	})
	return true
}
