// Package hostcheck is what a host has of what moor's runner needs, as facts the runner reads, and the lines a person
// reads about them. The runner prints them before it joins, and the moor command reads them over SSH. The types are
// domain's, so the portal keeps and shows the facts a runner reports.
package hostcheck

import "github.com/IniZio/moor/internal/domain"

// Facts are what one host has.
type Facts = domain.HostFacts

// Line is one need of a host.
type Line = domain.HostLine
