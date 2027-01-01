package main

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	msgsvc "iamhero.dev/internal/agentmsg/service"
	msgstore "iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/objectjob"
	"iamhero.dev/internal/page"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/repofile"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/settingscheck"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

func wireAttachmentUploads(w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, rdb *redis.Client,
	tasks *taskstore.MongoStorage, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger,
) error {
	if !cfg.R2.Enabled() {
		return nil
	}
	blobs, err := attachment.NewR2(cfg.R2.Endpoint, cfg.R2.Bucket, cfg.R2.AccessKeyID, cfg.R2.SecretKey)
	if err != nil {
		return err
	}
	plans, err := newPlans(ses, projects, pub, log)
	if err != nil {
		return err
	}
	ents, err := entitlements.New(entitlements.Config{Plans: plans, Counters: entitlements.NewRedisCounters(rdb), Logger: log})
	if err != nil {
		return err
	}
	messages, err := msgsvc.New(msgsvc.Config{Storage: msgstore.New(ses), Tasks: tasks, Logger: log})
	if err != nil {
		return err
	}
	// The waiter queues its deletes too, so that each one is retried.
	remove := objectjob.Deleter{Client: tc, Queue: cfg.Temporal.TaskQueue}.Delete
	att := attachment.New(ses).WithBlobs(blobs).WithEntitlements(ents).WithWatcher(messages).WithObjectDeletion(remove)
	pages := page.New(ses, page.NewR2Blobs(blobs)).WithLogger(log.Named("pages")).WithEntitlements(ents).WithObjectDeletion(remove)
	pages.SetNotifier(func(tenantID, taskID string) {
		if taskID == "" { // a public page: the list in the settings
			publishSettingsList(pub, log, tenantID, live.ListPages)
			return
		}
		publishObjectPanel(pub, log, tenantID, taskID, "pages")
	})
	ents.SetStorageUsed(entitlements.SumStorage(att.StorageUsed, pages.StorageUsed, repofile.NewStore(ses).StorageUsed))
	runs := runnerstore.NewRunStorage(ses)
	att.WithRunPublisher(runnersvc.RunUploadPublisher(runs, func(tenantID, taskID string) {
		publishObjectPanel(pub, log, tenantID, taskID, "attachments")
		publishRunChanged(pub, log, tenantID, taskID)
	}))
	att.WithHeldExpiry(objectjob.Expiry{Client: tc, Queue: cfg.Temporal.TaskQueue, Kind: "attachments", After: attachment.HeldDrop}.Schedule)
	attachment.RegisterDirectUploads(w, att)
	objectjob.RegisterDeletes(w, blobs.Delete)
	page.RegisterCopyJobs(w, pages, settingscheck.Results{Redis: rdb}, pub)
	page.RegisterDirectUploads(w, pages)
	return nil
}

func publishObjectPanel(pub event.Publisher, log *zap.Logger, tenantID, taskID, panel string) {
	evt, err := eventmodel.NewEvent("task.updated", tenantID, "object-worker", map[string]string{"id": taskID})
	if err != nil {
		return
	}
	evt.Meta.TaskPanels = []string{panel}
	publishBriefly(pub, log, evt)
}

func publishSettingsList(pub event.Publisher, log *zap.Logger, tenantID, list string) {
	evt, err := eventmodel.NewEvent(live.SettingsListTopic, tenantID, "object-worker", map[string]string{"list": list})
	if err != nil {
		return
	}
	publishBriefly(pub, log, evt)
}

// publishRunChanged refreshes the run's line, which lists its files.
func publishRunChanged(pub event.Publisher, log *zap.Logger, tenantID, taskID string) {
	evt, err := eventmodel.NewEvent(live.RunChangedTopic, tenantID, "object-worker", map[string]string{"taskID": taskID})
	if err != nil {
		return
	}
	publishBriefly(pub, log, evt)
}

func publishBriefly(pub event.Publisher, log *zap.Logger, evt *eventmodel.Event) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := pub.Publish(ctx, evt); err != nil {
		log.Warn("publish object update", zap.Error(err))
	}
}
