package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"bhm-be-go/internal/auth"
	"bhm-be-go/internal/billing"
	"bhm-be-go/internal/floorplan"
	"bhm-be-go/internal/httpapi"
	"bhm-be-go/internal/leasing"
	"bhm-be-go/internal/maintenance"
	"bhm-be-go/internal/platform"
	"bhm-be-go/internal/platform/migrations"
	"bhm-be-go/internal/property"
	"bhm-be-go/internal/workflow"
)

func main() {
	cfg, err := platform.LoadConfig()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	ctx := context.Background()
	pool, err := platform.OpenDatabase(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer pool.Close()
	if err := migrations.Apply(ctx, pool); err != nil {
		log.Fatalf("apply migrations: %v", err)
	}

	authSvc := auth.NewService(pool, cfg.SessionTTL, cfg.SessionIdleTTL)
	propertySvc := property.NewService(pool)
	billingSvc := billing.NewService(pool, cfg.AppTimezone)
	leasingSvc := leasing.NewService(pool, billingSvc, cfg.AppTimezone)
	maintenanceSvc := maintenance.NewService(pool)
	floorplanSvc := floorplan.NewService(pool, propertySvc)
	workflowSvc := workflow.NewService(propertySvc, leasingSvc, billingSvc, maintenanceSvc)
	handler := httpapi.NewServer(
		cfg, pool, authSvc, propertySvc, floorplanSvc, leasingSvc,
		maintenanceSvc, billingSvc, workflowSvc,
	)

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		log.Printf("bhm-be-go listening on %s", cfg.HTTPAddr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown: %v", err)
	}
}
