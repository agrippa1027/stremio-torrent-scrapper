package logging

import (
	"os"

	"charm.land/log/v2"
)

func Logger(level log.Level) *log.Logger {
	logger := log.New(os.Stdout)
	logger.SetLevel(level)
	return logger
}
