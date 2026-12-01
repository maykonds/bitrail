package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"koda/internal/bench"
	"koda/internal/store"
)

func runBench(args []string) error {
	if len(args) == 0 || args[0] != "report" {
		return fmt.Errorf("usage: koda bench report [--home <dir>] [--json]")
	}
	fs := flag.NewFlagSet("bench report", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	jsonOut := fs.Bool("json", false, "output raw JSON report")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	homeDir, err := resolveHome(*homeFlag)
	if err != nil {
		return err
	}
	rep, err := bench.BuildPassiveReport(store.New(homeDir))
	if err != nil {
		return err
	}
	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	fmt.Print(bench.FormatMarkdown(rep))
	return nil
}
