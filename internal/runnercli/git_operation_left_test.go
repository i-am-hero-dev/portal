package runnercli

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The refusal names what is left until the latest reopening, its own or a shared one, and
// a 429 whose body stalls is a refusal all the same.
func TestPullToken_NamesWhatIsLeftOfTheWait(t *testing.T) {
	for name, c := range map[string]struct {
		hub    answeringHub
		shared map[time.Duration]string // when another request is refused, and for how long
		left   []int
		start  time.Duration // when the token is asked for
	}{
		"its own refusal":                      {hub: answeringHub{answers: []int{300}}, left: []int{180, 181}},
		"a longer time than a pause is kept":   {hub: answeringHub{answers: []int{420}}, left: []int{300}},
		"a shared refusal":                     {hub: answeringHub{answers: []int{0}}, shared: map[time.Duration]string{30 * time.Second: "300"}, left: []int{210, 211}},
		"a longer shared one than is kept":     {hub: answeringHub{answers: []int{0}}, shared: map[time.Duration]string{0: "420"}, left: []int{300}},
		"a shared one that was extended":       {hub: answeringHub{answers: []int{0}}, shared: map[time.Duration]string{0: "300", 90 * time.Second: "300"}, left: []int{270}},
		"a pause that ends with the operation": {hub: answeringHub{answers: []int{120}}, left: []int{1}},
		"a 429 with a stalled body":            {hub: answeringHub{stalls: 429, answers: []int{0}}, left: []int{180, 181}},
		"a short one with a stalled body":      {hub: answeringHub{stalls: 429, answers: []int{5}}, left: []int{1}},
		"a long one, a shared one meanwhile":   {hub: answeringHub{stalls: 429, answers: []int{580}}, shared: map[time.Duration]string{30 * time.Second: "300"}, left: []int{460}},
		"an old long pause that is over":       {hub: answeringHub{answers: []int{300}}, shared: map[time.Duration]string{0: "3600"}, start: 310 * time.Second, left: []int{180, 181}},
		"a 200 with a stalled body":            {hub: answeringHub{stalls: 200, answers: []int{0}}, shared: map[time.Duration]string{30 * time.Second: "300"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := NewClient("http://hub.test", "paired")
				client.pause.base = &c.hub
				for at, retryAfter := range c.shared {
					if at == 0 {
						client.pause.close(bucketAPI, retryAfter)
						continue
					}
					time.AfterFunc(at, func() { client.pause.close(bucketAPI, retryAfter) })
				}
				time.Sleep(c.start)
				_, err := client.PullToken(t.Context(), "r", "acme/one")
				wait, limited := rateLimited(err)
				if len(c.left) == 0 {
					assert.False(t, limited, "%v", err)
					return
				}
				require.True(t, limited, "%v", err)
				// rateLimited cuts a long wait; the review takes the header, so it is read here.
				var refused *HubError
				require.ErrorAs(t, err, &refused)
				assert.Contains(t, c.left, int(namedFor(refused.RetryAfter)/time.Second), "%v, %s", err, wait)
			})
		})
	}
}
