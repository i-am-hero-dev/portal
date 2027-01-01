package mcpserver

import "sync"

// together runs the reads of one answer at the same time and waits for all:
// one after another, a slow moment of the database adds up with every read.
// Each read sets fields no other one touches.
func together(reads ...func()) {
	var wg sync.WaitGroup
	for _, read := range reads {
		wg.Go(read)
	}
	wg.Wait()
}
