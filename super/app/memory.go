package app

import "os"

// Go cleans up the memory each time it has doubled, and at the latest at 4 MB.
// A small app is there all the time: with many requests it cleaned up more than
// a hundred times a second. extraHeap counts as memory in use, so a small app
// cleans up at about 70 MB instead; a large one hardly notices. It is never
// written to, so it takes no memory itself.
var extraHeap []byte

const extraHeapSize = 32 << 20

// cleanUpLessOften leaves the choice to GOGC or GOMEMLIMIT when one is set.
func cleanUpLessOften() {
	if os.Getenv("GOGC") == "" && os.Getenv("GOMEMLIMIT") == "" {
		extraHeap = make([]byte, extraHeapSize)
	}
}
