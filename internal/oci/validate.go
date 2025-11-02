package oci

import (
	"errors"
	"fmt"

	"github.com/opencontainers/runtime-spec/specs-go"
	"go.uber.org/zap"
)

// Validate проверяет корректность прочитанного из config.json specs.Spec
func Validate(spec *specs.Spec) error {
	ociLog().Debug("config validation starting...")

	if spec == nil {
		ociLog().Warn("spec is nil")
		return errors.New("spec is nil")
	}

	var errs []error

	// root
	if spec.Root == nil {
		ociLog().Warn("missing root")
		errs = append(errs, errors.New("root is required"))
	} else {
		if spec.Root.Path == "" {
			ociLog().Warn("missing root.path")
			errs = append(errs, errors.New("root.path is required"))
		}
	}

	// process
	if spec.Process == nil {
		ociLog().Warn("missing process")
		errs = append(errs, errors.New("process is required"))
	} else {
		if len(spec.Process.Args) == 0 || spec.Process.Args[0] == "" {
			ociLog().Warn("process.args must not be empty")
			errs = append(errs, errors.New("process.args must not be empty"))
		}
	}

	// namespaces: уникальность типов
	if spec.Linux != nil {
		seen := map[specs.LinuxNamespaceType]bool{}
		for _, ns := range spec.Linux.Namespaces {
			if seen[ns.Type] {
				ociLog().Warn("duplicate namespace type", zap.String("type", string(ns.Type)))
				errs = append(errs, fmt.Errorf("duplicate namespace: %s", ns.Type))
			}
			seen[ns.Type] = true
		}
	}

	// mounts: непустые и уникальные destination
	destSeen := map[string]bool{}
	for _, m := range spec.Mounts {
		if m.Destination == "" {
			ociLog().Warn("mount.destination is empty")
			errs = append(errs, errors.New("mount.destination is empty"))
			continue
		}
		if destSeen[m.Destination] {
			ociLog().Warn("duplicate mount destination", zap.String("destination", m.Destination))
			errs = append(errs, fmt.Errorf("duplicate mount destination: %q", m.Destination))
		}
		destSeen[m.Destination] = true

		// /proc mount type
		if m.Destination == "/proc" && m.Type != "proc" {
			ociLog().Warn("/proc must be type=proc", zap.String("type", m.Type))
			errs = append(errs, fmt.Errorf("/proc must be type=proc (got %q)", m.Type))
		}
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	ociLog().Debug("config validation ok")
	return nil
}
