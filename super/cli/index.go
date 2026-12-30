package cli

import (
	commands "github.com/nicklasjeppesen/going_internal/super/cli/commands"
	migrate "github.com/nicklasjeppesen/going_internal/super/cli/commands/migrate"
	migration "github.com/nicklasjeppesen/going_internal/super/cli/commands/migration"
	groups "github.com/nicklasjeppesen/going_internal/super/cli/groups"

	"github.com/spf13/cobra"
)

func GetGroups() []*cobra.Group {

	return []*cobra.Group{
		groups.GeneratorGroup,
		groups.MigrateGroup,
		groups.ProjectGroup,
	}
}

func GetCommands() []*cobra.Command {
	return []*cobra.Command{
		commands.ControllerCmd,
		commands.ControllerAPICmd,
		commands.ModelCmd,
		migrate.MigrateCmd,
		migrate.RollbackCmd,
		migrate.StatusCmd,
		migration.MigrationCmd,
		commands.HubCmd,
		commands.MiddlewareCmd,
		commands.JobsCmd,
		commands.CertCmd,
		commands.EncryptionKeyCmd,
		commands.UpdateCmd,
		commands.SkillsUpdateCmd,
		commands.CheckCmd,
		commands.RouteListCmd,
	}
}
