package handlers

import (
	"math"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/orchestrator/views"
	"iamhero.dev/pkg/errx"
)

var errOldPage = errx.Validation("nothing was saved: the page is from before an update, load it again")

// chosen reads what each session is for: "tasks:<id>", "reviews:<id>", or ""
// for one that is not used.
func chosen(c fiber.Ctx) (tasks, reviews []string, err error) {
	if c.Request().PostArgs().Has("sessions") { // the form before it had this choice
		return nil, nil, errOldPage
	}
	for _, b := range c.Request().PostArgs().PeekMulti("use") {
		use, id, _ := strings.Cut(string(b), ":")
		switch {
		case use == "":
		case use == views.UseTasks && id != "":
			tasks = append(tasks, id)
		case use == views.UseReviews && id != "":
			reviews = append(reviews, id)
		default:
			return nil, nil, errx.Validation("unknown choice for a session: load the page again")
		}
	}
	return tasks, reviews, nil
}

func read(c fiber.Ctx) (*service.Input, error) {
	tasks, reviews, err := chosen(c)
	if err != nil {
		return nil, err
	}
	in := &service.Input{On: c.FormValue("on") != "", Goal: c.FormValue("goal"), HandOut: c.FormValue("hand_out"), Sessions: tasks, Reviewers: reviews}
	version, err := strconv.ParseInt(c.FormValue("version"), 10, 64)
	if err != nil {
		return nil, errOldPage
	}
	in.Version = &version
	if in.Executors, err = strconv.Atoi(strings.TrimSpace(c.FormValue("executors"))); err != nil {
		return nil, errx.Validation("live executors must be a whole number").On("executors")
	}
	if in.Heartbeat, err = strconv.Atoi(strings.TrimSpace(c.FormValue("heartbeat"))); err != nil {
		return nil, errx.Validation("the heartbeat must be a whole number of minutes").On("heartbeat")
	}
	daily, err := usd(c, "daily", "the daily limit")
	if err != nil {
		return nil, err
	}
	if daily != nil {
		in.DailyUSD = *daily
	}
	in.ReviewUSD, err = usd(c, "reviews_daily", "the daily limit of reviews")
	return in, err
}

// usd reads an amount, nil when the field is empty.
func usd(c fiber.Ctx, field, name string) (*float64, error) {
	raw := strings.TrimSpace(c.FormValue(field))
	if raw == "" {
		return nil, nil //nolint:nilnil // empty is an answer
	}
	if i := strings.LastIndexAny(raw, ",."); i >= 0 && len(raw)-i > 3 { // 1,000 and 1.000 are not one dollar
		return nil, errx.Validation("write " + name + " without a thousands separator and with two decimals at most, like 1000 or 2.50").On(field)
	}
	v, err := strconv.ParseFloat(strings.Replace(raw, ",", ".", 1), 64)
	if err != nil || math.IsNaN(v) || strings.ContainsAny(raw, "eExX_") { // 1e-3 has more than two decimals
		return nil, errx.Validation(name + " must be a number of USD").On(field)
	}
	return &v, nil
}
