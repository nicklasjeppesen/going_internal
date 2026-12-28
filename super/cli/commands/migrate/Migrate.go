package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"

	groups "github.com/nicklasjeppesen/going_internal/super/cli/groups"
	"github.com/nicklasjeppesen/going_internal/super/constants"
	dbcreator "github.com/nicklasjeppesen/going_internal/super/db/drivers"
	"github.com/nicklasjeppesen/going_internal/super/db/types"
	"github.com/nicklasjeppesen/going_internal/super/util"
	"github.com/spf13/cobra"
)

// defaultDriver is the driver for the database in .env.
func defaultDriver() types.IDrivers {
	util.LoadEnv() // Load the .env. before anything
	return dbcreator.DefaultDBConnection(context.Background()).Driver
}

// MigrateCmd runs the migrations that haven't run yet.
var MigrateCmd = &cobra.Command{
	GroupID:      groups.MigrateGroup.ID,
	Use:          "migrate",
	Short:        "run migration  - ex. migrate",
	Long:         `run migration  - ex. migrate`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Println("Running migrations")
		return defaultDriver().Migrate(constants.DB_MIGRATION_DEFAULT_FILE_PATH)
	},
}

// RollbackCmd undoes the last migrations.
var RollbackCmd = newRollbackCmd()

func newRollbackCmd() *cobra.Command {
	var steps int
	command := &cobra.Command{
		GroupID: groups.MigrateGroup.ID,
		Use:     "migrate:rollback",
		Short:   "Undo the last migrations - ex. migrate:rollback --step=2",
		Long: `Undo the migrations the last migrate ran, by running their -- +down sections.
With --step, undo that many of the last migrations instead.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("step") && steps < 1 {
				return errors.New("--step must be at least 1")
			}
			return defaultDriver().Rollback(constants.DB_MIGRATION_DEFAULT_FILE_PATH, steps)
		},
	}
	command.Flags().IntVar(&steps, "step", 0, "how many migrations to undo (default: all from the last migrate)")
	return command
}

// StatusCmd lists the migrations.
var StatusCmd = &cobra.Command{
	GroupID:      groups.MigrateGroup.ID,
	Use:          "migrate:status",
	Short:        "Show which migrations have run",
	Long:         `Show which migrations have run, and in which batch`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		statuses, err := defaultDriver().MigrationStatus(constants.DB_MIGRATION_DEFAULT_FILE_PATH)
		if err != nil {
			return err
		}
		return printStatus(cmd.OutOrStdout(), statuses)
	},
}

func printStatus(output io.Writer, statuses []types.MigrationStatus) error {
	table := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "STATUS\tBATCH\tMIGRATION")
	for _, status := range statuses {
		state, batch := "Pending", "-"
		if status.Ran {
			state = "Ran"
			if status.Batch > 0 {
				batch = fmt.Sprint(status.Batch)
			}
		}
		if status.FileMissing {
			state = "Ran, file missing"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\n", state, batch, status.Filename)
	}
	return table.Flush()
}
