package main

import (
    "log"
    "time"
)

func LogDuration(operation string, start time.Time) {

    log.Printf(
        "[PERF] %s: %s",
        operation,
        time.Since(start),
    )
}
