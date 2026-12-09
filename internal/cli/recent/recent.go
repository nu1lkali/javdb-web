// Package recent 提供最近浏览影片列表命令。
package recent

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/nu1lkali/javdb-web/internal/display"
	"github.com/nu1lkali/javdb-web/internal/environment"
	"github.com/nu1lkali/javdb-web/internal/i18n"
	"github.com/nu1lkali/javdb-web/internal/record"
	"github.com/nu1lkali/javdb-web/internal/session"
)

// New builds the recently viewed movies command.
func New(options *session.Options, streams *environment.Streams) *cobra.Command {
	var hasMagnets bool
	var asJSON, asNDJSON bool
	producer := &record.MovieListProducer{
		Name: "recent",
		ClientFactory: func() (*session.Client, error) {
			return session.NewRequired(options)
		},
		Fetch: func(ctx context.Context, c *session.Client) ([]map[string]any, error) {
			movies, err := c.RecentViewed(ctx)
			if err != nil {
				return nil, err
			}
			if hasMagnets {
				movies = display.FilterMoviesWithMagnets(movies)
			}
			return movies, nil
		},
		JSON: func(movies []map[string]any) (map[string]any, error) {
			return map[string]any{"movies": movies}, nil
		},
	}
	cmd := &cobra.Command{
		Use:   "recent",
		Short: i18n.T("command.recent"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return producer.Execute(streams, asNDJSON, asJSON)
		},
	}
	cmd.Flags().BoolVar(&hasMagnets, "has-magnets", false, i18n.T("flag.has_magnets"))
	cmd.Flags().BoolVar(&asJSON, "json", false, i18n.T("flag.json"))
	cmd.Flags().BoolVar(&asNDJSON, "ndjson", false, i18n.T("flag.ndjson"))
	return cmd
}

func writeMovies(w, errW io.Writer, movies []map[string]any) error {
	if len(movies) == 0 {
		_, err := fmt.Fprintln(errW, i18n.T("result.empty"))
		return err
	}
	for _, row := range display.ProjectMovies(movies) {
		if _, err := fmt.Fprintln(w, row.Line()); err != nil {
			return err
		}
	}
	return nil
}
