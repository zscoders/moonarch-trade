package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	_ "github.com/jackc/pgx/v5/stdlib"
	"log"
	"moonarch-backend/internal/shield"
	"moonarch-backend/internal/workspace"
	"os"
	"time"
)

func main() {
	ruleVersion := flag.Bool("rule-version", false, "print the compiled AR-Shield inference rule")
	screens := flag.Int64("screens", -1, "freeze at this security snapshot")
	quotes := flag.Int64("quotes", -1, "freeze at this research quote")
	latest := flag.Bool("latest", false, "export recent inference inputs")
	window := flag.Int("inference-window", 0, "number of recent screens to export without exit labels")
	var cohort workspace.ResearchCohort
	flag.Int64Var(&cohort.From, "cohort-from", 0, "first baseline discovery screen (inclusive)")
	flag.Int64Var(&cohort.Through, "cohort-through", 0, "last baseline discovery screen (inclusive)")
	flag.Int64Var(&cohort.After, "after-screen", 0, "select the first fresh screen per baseline discovery after this watermark")
	flag.StringVar(&cohort.Rule, "evaluate-rule", "", "replay the cohort with this AR-Shield rule")
	flag.Parse()
	if *ruleVersion {
		fmt.Println(shield.Version)
		return
	}
	if *screens < -1 || *quotes < -1 {
		log.Fatal("invalid watermark")
	}
	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store := workspace.Store{DB: db}
	if *window != 0 {
		if *latest || cohort != (workspace.ResearchCohort{}) || *screens != -1 || *quotes != -1 {
			log.Fatal("inference window requires current screens and no replay options")
		}
		err = store.ExportInferenceWindow(ctx, os.Stdout, *window)
	} else if *latest && cohort.Rule != "" && cohort.From == 0 && cohort.Through == 0 && cohort.After == 0 {
		err = store.ExportResearchRecentRule(ctx, os.Stdout, *screens, *quotes, cohort.Rule)
	} else if cohort != (workspace.ResearchCohort{}) {
		if *latest {
			log.Fatal("cohort replay requires frozen watermarks")
		}
		err = store.ExportResearchCohort(ctx, os.Stdout, *screens, *quotes, cohort)
	} else {
		err = store.ExportResearch(ctx, os.Stdout, *screens, *quotes, *latest)
	}
	if err != nil {
		log.Fatal(err)
	}
}
