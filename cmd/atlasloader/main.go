package main

import (
	"fmt"
	"io"
	"os"

	"ariga.io/atlas-provider-gorm/gormschema"
	"github.com/FlamesNekys/pulse-backend/internal/store/postgres"
)

func main() {
	stmts, err := gormschema.New("postgres").Load(postgres.AtlasModels()...)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "atlas load:", err)
		os.Exit(1)
	}
	_, _ = io.WriteString(os.Stdout, stmts)
}
