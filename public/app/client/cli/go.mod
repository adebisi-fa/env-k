module github.com/envkey/envkey/public/app/client/cli

go 1.22

require (
	github.com/danieljoos/wincred v1.2.2
	github.com/envkey/envkey/public/sdks/envkey-source v0.0.0
	github.com/gorilla/mux v1.8.0
	github.com/gorilla/websocket v1.5.0
	github.com/spf13/cobra v1.1.3
	github.com/zalando/go-keyring v0.2.6
	golang.org/x/crypto v0.0.0-20210513164829-c07d793c2f9a
	golang.org/x/term v0.0.0-20210220032956-6a3ed077a48d
)

require (
	al.essio.dev/pkg/shellescape v1.5.1 // indirect
	github.com/godbus/dbus/v5 v5.1.0 // indirect
	github.com/inconshreveable/mousetrap v1.0.0 // indirect
	github.com/spf13/pflag v1.0.5 // indirect
	golang.org/x/sys v0.26.0 // indirect
)

replace github.com/envkey/envkey/public/sdks/envkey-source => ../../../sdks/envkey-source
