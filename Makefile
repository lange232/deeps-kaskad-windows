GO ?= go

.PHONY: all msi test
all: msi

msi:
	GO="$(GO)" bash installer/build-kaskad-msi.sh

test:
	GOWORK=off GOCACHE="$(CURDIR)/.deps/gocache" GOPATH="$(CURDIR)/.deps/gopath" "$(GO)" test -mod=readonly \
		./kaskad ./tunnelfiles ./provision ./confedit ./appscan ./version ./uiwails ./uiwails/dashboard ./uiwails/windowstate ./vpnlink
	bash installer/kaskad-version_test.sh
