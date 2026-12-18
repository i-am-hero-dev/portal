package handlers

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier/views"
	"iamhero.dev/internal/tiercalib"
	"iamhero.dev/pkg/errx"
)

// Calibrator builds a project's calibration report.
type Calibrator interface {
	Report(ctx context.Context, projectID string, want *tiercalib.Group) (tiercalib.Report, error)
	// Rows returns key, title and status of the tasks with the given keys.
	Rows(ctx context.Context, projectID string, keys []string) ([]*taskmodel.Task, error)
}

// WithCalibration adds the project's tier calibration page.
func (h *Handler) WithCalibration(c Calibrator) *Handler {
	h.calib = c
	return h
}

// calibration renders the page. The project is loaded through the project
// service first, so a project of another tenant is a 404 before any task is read.
func (h *Handler) calibration(c fiber.Ctx) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	rep, err := h.calib.Report(c.Context(), p.ID.Hex(), nil)
	if err != nil {
		return err
	}
	return render(c, views.CalibrationPage(&views.CalibrationView{
		ProjectID: p.ID.Hex(), ProjectKey: p.Key, ProjectName: p.Name, Report: rep,
	}))
}

// tasksPerPage is how many task keys one page of a group lists.
const tasksPerPage = 100

// calibrationTasks lists the tasks behind one number of the report. The group
// comes from the URL and is validated; the tasks are read the same way as for
// the report, under the same project, tenant and area, and the page cuts the
// list, so any group can be read to its last task.
func (h *Handler) calibrationTasks(c fiber.Ctx) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	g, err := tiercalib.ParseGroup(c.Query("k"), c.Query("a"), c.Query("b"))
	if err != nil {
		return errx.Validation("unknown group of tasks")
	}
	rep, err := h.calib.Report(c.Context(), p.ID.Hex(), &g)
	if err != nil {
		return err
	}
	keys := sortedKeys(rep.Wanted.Keys)
	pages := (len(keys) + tasksPerPage - 1) / tasksPerPage
	page := min(max(fiber.Query[int](c, "p", 1), 1), max(pages, 1))
	from := (page - 1) * tasksPerPage
	pageKeys := keys[from:min(from+tasksPerPage, len(keys))]
	// Only this page's tasks are read for their title and status.
	rows, err := h.calib.Rows(c.Context(), p.ID.Hex(), pageKeys)
	if err != nil {
		return err
	}
	return render(c, views.CalibrationTasksPage(&views.CalibrationTasksView{
		ProjectID: p.ID.Hex(), ProjectName: p.Name, Group: g, Title: g.Title(),
		Rows: views.CalibrationRows(pageKeys, rows), Total: len(keys), Page: page, Pages: pages,
	}))
}

// sortedKeys orders task keys by project prefix, then by number, so LANE-99
// comes before LANE-100 and every page cut of the list is stable. A plain string
// sort would put LANE-100 before LANE-2. The input is not changed.
func sortedKeys(in []string) []string {
	keys := slices.Clone(in)
	slices.SortStableFunc(keys, func(a, b string) int {
		pa, na := splitKey(a)
		pb, nb := splitKey(b)
		if c := cmp.Compare(pa, pb); c != 0 {
			return c
		}
		return cmp.Compare(na, nb)
	})
	return keys
}

// splitKey is the project part and the number of "HERO-12"; a key without a
// number sorts with number 0.
func splitKey(k string) (project string, n int) {
	project, num, ok := strings.Cut(k, "-")
	if !ok {
		return k, 0
	}
	n, _ = strconv.Atoi(num) //nolint:errcheck // a bad number sorts as 0
	return project, n
}
