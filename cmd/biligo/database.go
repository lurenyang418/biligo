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
		return errors.New("usage: biligo db inspect --source FILE | biligo db snapshot --source FILE --output FILE")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	options := flag.NewFlagSet("biligo db "+args[0], flag.ContinueOnError)
	options.SetOutput(stderr)
	source := options.String("source", "", "existing SQLite database")
	var output *string
	switch args[0] {
	case "inspect":
	case "snapshot":
		output = options.String("output", "", "new snapshot path")
	default:
		return fmt.Errorf("unknown database command %q", args[0])
	}
	if err := options.Parse(args[1:]); err != nil {
		return err
	}
	if options.NArg() != 0 {
		return errors.New("unexpected positional database arguments")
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
