//go:build !pro
// +build !pro

package dependency_injection_adapter

import (
	"go.uber.org/dig"
)

func Register(di *dig.Container) {}
