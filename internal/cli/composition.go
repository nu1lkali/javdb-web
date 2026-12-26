package cli

import (
	"github.com/spf13/cobra"

	actorcmd "github.com/nu1lkali/javdb-web/internal/cli/actor"
	assetscmd "github.com/nu1lkali/javdb-web/internal/cli/assets"
	authcmd "github.com/nu1lkali/javdb-web/internal/cli/auth"
	browsecmd "github.com/nu1lkali/javdb-web/internal/cli/browse"
	cachecmd "github.com/nu1lkali/javdb-web/internal/cli/cache"
	codecmd "github.com/nu1lkali/javdb-web/internal/cli/code"
	collectionscmd "github.com/nu1lkali/javdb-web/internal/cli/collections"
	commentscmd "github.com/nu1lkali/javdb-web/internal/cli/comments"
	configcmd "github.com/nu1lkali/javdb-web/internal/cli/config"
	detailcmd "github.com/nu1lkali/javdb-web/internal/cli/detail"
	directorcmd "github.com/nu1lkali/javdb-web/internal/cli/director"
	listcmd "github.com/nu1lkali/javdb-web/internal/cli/list"
	listscmd "github.com/nu1lkali/javdb-web/internal/cli/lists"
	magnetscmd "github.com/nu1lkali/javdb-web/internal/cli/magnets"
	makercmd "github.com/nu1lkali/javdb-web/internal/cli/maker"
	markcmd "github.com/nu1lkali/javdb-web/internal/cli/mark"
	rankingscmd "github.com/nu1lkali/javdb-web/internal/cli/rankings"
	recentcmd "github.com/nu1lkali/javdb-web/internal/cli/recent"
	searchcmd "github.com/nu1lkali/javdb-web/internal/cli/search"
	seriescmd "github.com/nu1lkali/javdb-web/internal/cli/series"
	tagscmd "github.com/nu1lkali/javdb-web/internal/cli/tags"
	top250cmd "github.com/nu1lkali/javdb-web/internal/cli/top250"
	unmarkcmd "github.com/nu1lkali/javdb-web/internal/cli/unmark"
	updatecmd "github.com/nu1lkali/javdb-web/internal/cli/update"
	wantcmd "github.com/nu1lkali/javdb-web/internal/cli/want"
	watchedcmd "github.com/nu1lkali/javdb-web/internal/cli/watched"
	modelcmd "github.com/nu1lkali/javdb-web/internal/cli/model"
	webcmd "github.com/nu1lkali/javdb-web/internal/cli/web"
	"github.com/nu1lkali/javdb-web/internal/environment"
	"github.com/nu1lkali/javdb-web/internal/session"
)

func addCommands(command *cobra.Command, options *session.Options, streams *environment.Streams) {
	// 保持原 root.go 的 AddCommand 顺序，避免 help 与 completion 输出漂移。
	command.AddCommand(authcmd.New(options, streams))
	command.AddCommand(configcmd.New(streams))
	command.AddCommand(cachecmd.New(streams))
	command.AddCommand(searchcmd.New(options, streams))
	command.AddCommand(detailcmd.New(options, streams))
	command.AddCommand(commentscmd.New(options, streams))
	command.AddCommand(magnetscmd.New(options, streams))
	command.AddCommand(tagscmd.New(options, streams))
	command.AddCommand(browsecmd.New(options, streams))
	command.AddCommand(actorcmd.New(options, streams))
	command.AddCommand(assetscmd.New(options, streams))
	command.AddCommand(seriescmd.New(options, streams))
	command.AddCommand(makercmd.New(options, streams))
	command.AddCommand(directorcmd.New(options, streams))
	command.AddCommand(codecmd.New(options, streams))
	command.AddCommand(listcmd.New(options, streams))
	command.AddCommand(watchedcmd.New(options, streams))
	command.AddCommand(wantcmd.New(options, streams))
	command.AddCommand(recentcmd.New(options, streams))
	command.AddCommand(collectionscmd.New(options, streams))
	command.AddCommand(markcmd.New(options, streams))
	command.AddCommand(unmarkcmd.New(options, streams))
	command.AddCommand(rankingscmd.New(options, streams))
	command.AddCommand(top250cmd.New(options, streams))
	command.AddCommand(listscmd.New(options, streams))
	command.AddCommand(updatecmd.New(options, streams))
	command.AddCommand(modelcmd.New(options, streams))
	command.AddCommand(webcmd.New(options, streams))
}
