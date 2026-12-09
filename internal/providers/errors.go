package providers

import "errors"

var ErrSimulatorInProduction = errors.New("simulated provider is forbidden in production")
