package main

import (
	"time"

	"kodbox/internal/box"
	"kodbox/internal/config"
)

func newBoxes(c config.Containers) *box.Runner {
	c = c.WithDefaults()
	return box.New(box.Config{Command: c.Command, Socket: c.Socket, Image: c.Image, MemoryMB: c.MemoryMB, DiskMB: c.DiskMB, CPUs: c.CPUs,
		PIDs: c.PIDs, Lifetime: time.Duration(c.Hours) * time.Hour, PerAccount: c.PerAccount, Total: c.Total})
}
