// Package mesh is the mesh.homelabb.cc wrapper around the generic hostcfg
// package: it implies the mesh domain, provides the SSH store for the-freezer
// and keeps the original mesh CLI working.
package mesh

import (
	"context"
	"fmt"
	"strings"

	"caddy/hostcfg"
)

// MeshDomain is the private DNS zone served by the mesh ingress.
const MeshDomain = "mesh.homelabb.cc"

// NormalizeName turns a service prefix or a full hostname into a full mesh
// hostname. "homeassistant" and "homeassistant.mesh.homelabb.cc" both become
// "homeassistant.mesh.homelabb.cc".
func NormalizeName(name string) (string, error) {
	host := hostcfg.CanonicalHost(name)
	if host == "" {
		return "", fmt.Errorf("empty service name")
	}
	if host != MeshDomain && !strings.HasSuffix(host, "."+MeshDomain) {
		host += "." + MeshDomain
	}
	normalized, err := hostcfg.NormalizeHost(host)
	if err != nil {
		return "", fmt.Errorf("invalid service name %q: %w", name, err)
	}
	return normalized, nil
}

// File is a parsed Caddyfile with mesh-aware host lookups.
type File struct {
	*hostcfg.File
}

// Parse parses a Caddyfile.
func Parse(data []byte) *File {
	return &File{File: hostcfg.Parse(data)}
}

// Block returns the single block matching a mesh service name.
func (f *File) Block(name string) (*hostcfg.Block, error) {
	host, err := NormalizeName(name)
	if err != nil {
		return nil, err
	}
	return f.File.Host(host)
}

// Services lists every hostname and upstream in the file.
func (f *File) Services() []hostcfg.Entry {
	return f.File.Hosts()
}

// AddService appends a mesh block, reusing the file's import snippets.
func (f *File) AddService(name, upstream string) ([]byte, error) {
	host, err := NormalizeName(name)
	if err != nil {
		return nil, err
	}
	imports := f.File.ExistingImports()
	if len(imports) == 0 {
		imports = []string{"import mesh_tls"}
	}
	return f.File.AddHost(host, upstream, imports)
}

// EditService replaces only the reverse_proxy dial of a mesh block.
func (f *File) EditService(name, upstream string) ([]byte, error) {
	host, err := NormalizeName(name)
	if err != nil {
		return nil, err
	}
	return f.File.EditHost(host, upstream)
}

// RemoveService deletes a mesh block.
func (f *File) RemoveService(name string) ([]byte, error) {
	host, err := NormalizeName(name)
	if err != nil {
		return nil, err
	}
	return f.File.RemoveHost(host)
}

// ShowService returns the raw block for a mesh service.
func (f *File) ShowService(name string) ([]byte, error) {
	host, err := NormalizeName(name)
	if err != nil {
		return nil, err
	}
	return f.File.ShowHost(host)
}

// Aliases and helpers so the mesh CLI keeps using the generic core.
type (
	LocalStore   = hostcfg.LocalStore
	Store        = hostcfg.Store
	ApplyOptions = hostcfg.ApplyOptions
	ApplyResult  = hostcfg.ApplyResult
)

// Apply runs the generic backup, validate, restore and reload flow.
func Apply(ctx context.Context, store Store, mutate func([]byte) ([]byte, error), opts ApplyOptions) (ApplyResult, error) {
	return hostcfg.Apply(ctx, store, mutate, opts)
}
