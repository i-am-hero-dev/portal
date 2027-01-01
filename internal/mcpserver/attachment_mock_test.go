package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/utc"
)

// attaches wires the file store with files of WORK-1, of the project WORK, of a
// task and of a project that the caller may not see.
func (r *rig) attaches() (files *mcpmocks.Attachments, own, shared, hiddenTask, hiddenProject *attachment.Attachment) {
	files = mcpmocks.NewAttachments(r.t)
	r.cfg.Attachments = files
	file := func(taskID, projectID bson.ObjectID, name string) *attachment.Attachment {
		a := &attachment.Attachment{ID: bson.NewObjectID(), TaskID: taskID, ProjectID: projectID, Name: name, ContentType: "text/markdown; charset=utf-8"}
		files.EXPECT().Get(mock.Anything, a.ID.Hex()).Return(a, nil).Maybe()
		return a
	}
	gone := bson.NewObjectID()
	r.tasks.Service.EXPECT().GetByID(mock.Anything, gone.Hex()).Return(nil, task.ErrTaskNotFound).Maybe()
	return files, file(r.work.ID, bson.NilObjectID, "brief.md"), file(bson.NilObjectID, r.project.ID, "plan.md"),
		file(gone, bson.NilObjectID, "keep.md"), file(bson.NilObjectID, bson.NewObjectID(), "private.md")
}

// delete_attachment removes a file the token sees; a file of a hidden task or
// project is refused and no delete is asked for.
func TestAttachments_AgentDeletes(t *testing.T) {
	r := newRig(t)
	files, own, shared, hiddenTask, hiddenProject := r.attaches()
	files.EXPECT().Delete(mock.Anything, own.ID.Hex()).Return(own, nil).Once()
	files.EXPECT().Delete(mock.Anything, shared.ID.Hex()).Return(shared, nil).Once()
	r.serve()
	del := func(id bson.ObjectID) map[string]any { return map[string]any{"attachment_id": id.Hex()} }

	assert.Contains(t, r.must("delete_attachment", del(own.ID)), `"deleted":"`+own.ID.Hex()+`"`)
	r.must("delete_attachment", del(shared.ID))
	for _, a := range []*attachment.Attachment{hiddenTask, hiddenProject} {
		assert.Contains(t, r.refused("delete_attachment", del(a.ID)), "not found", a.Name)
	}
}

// get_task lists the files; a download answers a link and the inline text, and
// none for a file out of reach.
func TestAttachments_AgentListsAndDownloads(t *testing.T) {
	r := newRig(t)
	r.noComments()
	files, own, shared, hiddenTask, hiddenProject := r.attaches()
	files.EXPECT().List(mock.Anything, r.work.ID).Return([]*attachment.Attachment{own}, nil).Once()
	files.EXPECT().ListForProject(mock.Anything, r.project.ID).Return([]*attachment.Attachment{shared}, nil).Once()
	files.EXPECT().NewDownloadLink(mock.Anything, own).Return("tok-dl", utc.Now(), nil).Once()
	files.EXPECT().InlineText(mock.Anything, own).Return("# brief\nship it", nil).Once()
	r.serve()

	text := r.must("get_task", map[string]any{"task_key": "WORK-1"})
	for _, want := range []string{`"attachments":[{`, `"id":"` + own.ID.Hex() + `"`, `"name":"brief.md"`, `"name":"plan.md"`} {
		assert.Contains(t, text, want)
	}
	text = r.must("attachment_download_url", map[string]any{"attachment_id": own.ID.Hex()})
	assert.Contains(t, text, `"download_url":"http://hub.test/downloads/tok-dl"`)
	assert.Contains(t, text, `"content":"# brief\nship it"`)
	for _, a := range []*attachment.Attachment{hiddenTask, hiddenProject} {
		got := r.refused("attachment_download_url", map[string]any{"attachment_id": a.ID.Hex()})
		assert.NotContains(t, got, "/downloads/", a.Name)
	}
}

// An upload link is given for a project the token sees, and for no other.
func TestAttachments_ProjectFilesFollowTheTokenArea(t *testing.T) {
	r := newRig(t)
	files, _, _, _, _ := r.attaches()
	files.EXPECT().NewProjectUploadLink(mock.Anything, r.project.ID).Return("tok-up", utc.Now(), nil).Once()
	files.EXPECT().SupportsDirectUploads().Return(false).Once()
	r.serve()

	assert.Contains(t, r.refused("attachment_upload_url", map[string]any{"project_key": "DEMO"}), "project not found")
	assert.Contains(t, r.must("attachment_upload_url", map[string]any{"project_key": "WORK"}), "http://hub.test/uploads/tok-up")
}
