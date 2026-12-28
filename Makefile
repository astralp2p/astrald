# Every build a deployer performs, named once.
#
# VERSION derives from git describe, so the version a binary reports and an image
# tag name the exact commit they were built from; override IMAGE to push to a
# registry namespace. A distribution sets DEVICE_CLASS to the class of device it
# is made for, e.g. `make build DEVICE_CLASS=desktop`; without it a node reports
# the class unknown.

IMAGE        ?= astrald
VERSION      ?= $(shell git describe --tags --always --dirty)
DEVICE_CLASS ?=
LDFLAGS      := -s -w -X github.com/astralp2p/astrald/core.Version=$(VERSION) -X github.com/astralp2p/astrald/core.DeviceClass=$(DEVICE_CLASS)

.PHONY: build image

# Static binaries into bin/. Pure-Go SQLite makes CGO_ENABLED=0 work; the ./
# prefix matters — `go build .` at the repo root builds an empty stub. The build
# flags are the Dockerfile build stage's: -trimpath keeps the build directory out
# of the binary, -s -w drop the symbol table and DWARF, and -X stamps VERSION and
# DEVICE_CLASS into the binary. One binary, one recipe.
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/astrald ./cmd/astrald
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/astral-query ./cmd/astral-query

# The image, tagged with the version it was built from and as latest.
image:
	docker build --build-arg VERSION=$(VERSION) --build-arg DEVICE_CLASS=$(DEVICE_CLASS) -t $(IMAGE):$(VERSION) -t $(IMAGE):latest .
