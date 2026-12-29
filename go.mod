module github.com/dfmpd/dfmpd

go 1.27.2

require (
	github.com/dfmpd/dfmpd-sdk v0.0.0-20261021232921-c5fb69506632
	github.com/godbus/dbus/v5 v5.2.2
	github.com/pelletier/go-toml/v2 v2.2.4
)

require golang.org/x/sys v0.27.0 // indirect

replace github.com/dfmpd/dfmpd-sdk => ../SDK
