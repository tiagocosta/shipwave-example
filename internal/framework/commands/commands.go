// Package commands runs the commands of the app, such as
// "roles grant john@example.com admin": cmd/main.go runs one when it is given
// arguments, instead of the servers.
package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
)

// ErrUsage is the error of a command run with the wrong arguments: cmd/main.go
// prints Usage with it.
var ErrUsage = errors.New("invalid command")

// Commands are the commands of the app, on its usecases.
type Commands struct {
	grant     *usecase.GrantRoleUsecase
	revoke    *usecase.RevokeRoleUsecase
	userEmail *usecase.GetUserByEmailUsecase
}

func New(grant *usecase.GrantRoleUsecase, revoke *usecase.RevokeRoleUsecase, userEmail *usecase.GetUserByEmailUsecase) *Commands {
	return &Commands{grant: grant, revoke: revoke, userEmail: userEmail}
}

// Usage is the help of the commands, with the roles of domain.KnownRoles.
func Usage() string {
	return `usage:
  roles grant  <email> <role>   gives a role to the user with the e-mail
  roles revoke <email> <role>   takes a role from the user with the e-mail
  roles list   <email>          lists the roles of the user with the e-mail

roles: ` + rolesText(domain.KnownRoles)
}

// Run runs the command of args, such as ["roles", "list", "john@example.com"],
// and writes its result to out. Wrong arguments give an error wrapping
// ErrUsage.
func (c *Commands) Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: no command", ErrUsage)
	}
	switch args[0] {
	case "roles":
		return c.roles(ctx, args[1:], out)
	default:
		return fmt.Errorf("%w: unknown command %q", ErrUsage, args[0])
	}
}

func (c *Commands) roles(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: roles needs grant, revoke or list", ErrUsage)
	}

	var (
		user *domain.User
		err  error
	)
	switch sub, rest := args[0], args[1:]; {
	case (sub == "grant" || sub == "revoke") && len(rest) != 2:
		return fmt.Errorf("%w: roles %s needs <email> <role>", ErrUsage, sub)
	case sub == "grant":
		user, err = c.grant.Execute(ctx, rest[0], rest[1])
	case sub == "revoke":
		user, err = c.revoke.Execute(ctx, rest[0], rest[1])
	case sub == "list" && len(rest) != 1:
		return fmt.Errorf("%w: roles list needs <email>", ErrUsage)
	case sub == "list":
		user, err = c.userEmail.Execute(ctx, rest[0])
	default:
		return fmt.Errorf("%w: unknown roles command %q", ErrUsage, sub)
	}
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(out, "%s: %s\n", user.Email, rolesText(user.Roles))
	return err
}

// rolesText is the roles as the commands print them: "admin, support", or
// "no roles".
func rolesText(roles []domain.Role) string {
	if len(roles) == 0 {
		return "no roles"
	}
	names := make([]string, len(roles))
	for i, role := range roles {
		names[i] = string(role)
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}
