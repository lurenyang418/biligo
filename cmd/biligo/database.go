package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"biligo/internal/database"
)

func databaseCommand(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: biligo db inspect --source FILE | biligo db snapshot --source FILE --output FILE | biligo db migrate --source FILE --backup FILE --output FILE | biligo db import-config --source DATABASE --toml FILE [--apply]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	options := flag.NewFlagSet("biligo db "+args[0], flag.ContinueOnError)
	options.SetOutput(stderr)
	source := options.String("source", "", "existing SQLite database")
	var output, backup, tomlPath *string
	var apply *bool
	switch args[0] {
	case "inspect":
	case "snapshot":
		output = options.String("output", "", "new snapshot path")
	case "migrate":
		output = options.String("output", "", "new migrated database")
		backup = options.String("backup", "", "new backup path")
	case "import-config":
		tomlPath = options.String("toml", "", "TOML configuration file")
		apply = options.Bool("apply", false, "write missing settings into the destination")
	default:
		return fmt.Errorf("unknown database command %q", args[0])
	}
	if err := options.Parse(args[1:]); err != nil {
		return err
	}
	if options.NArg() != 0 {
		return errors.New("unexpected positional database arguments")
	}
	if tomlPath != nil {
		report, err := database.ImportHEITOML(ctx, *source, *tomlPath, !*apply)
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	if backup != nil {
		report, err := database.MigrateHEICopy(ctx, *source, *backup, *output)
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}

	var report database.DatabaseReport
	var err error
	if output == nil {
		report, err = database.InspectDatabase(ctx, *source)
	} else {
		report, err = database.SnapshotDatabase(ctx, *source, *output)
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		return err
	}
	if !report.IntegrityOK {
		return database.ErrSnapshotIntegrity
	}
	return nil
}
