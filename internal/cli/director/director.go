// Package director 提供实体影片列表命令。
package director

import (
	"github.com/spf13/cobra"

	"github.com/nu1lkali/javdb-web/internal/command"
	"github.com/nu1lkali/javdb-web/internal/environment"
	"github.com/nu1lkali/javdb-web/internal/i18n"
	"github.com/nu1lkali/javdb-web/internal/session"
)

// New builds the director filmography command.
func New(options *session.Options, streams *environment.Streams) *cobra.Command {
	return command.New("director", "director REF", i18n.T("command.director"), options, streams)
}
