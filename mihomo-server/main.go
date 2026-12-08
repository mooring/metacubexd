// mxserver: a small Go control server for mihomo.
//
// It supervises a mihomo binary (sidecar), stores named profiles on disk,
// serves the prebuilt MetaCubeXD web UI, and exposes a token-authenticated
// control API for the things mihomo's own API cannot do: profile CRUD,
// subscription import, profile activation (switching), and appending
// persistent override rules.
//
// The browser talks to mihomo's external-controller API directly for
// nodes / connections / rules / logs; this server only manages files and
// the kernel process.
//
// The implementation lives under src/, one package per module; this
// file is only the entry point.
package main

import "mxserver/src/server"

func main() {
	server.Main()
}
