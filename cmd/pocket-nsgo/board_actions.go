package main

import (
	"github.com/frostyard/pocket/internal/pocket"
)

type boardEditor struct {
	row                        pocket.BoardRow
	action, max, until, thread string
}
