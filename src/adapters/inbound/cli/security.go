package main

import (
	"github.com/datosbolivia/open-knowledge-format/src/adapters/inbound/httpserver"
)

func hostIsBlocked(host string) bool {
	return httpserver.HostIsBlocked(host)
}

func validateOutboundURL(raw string) (string, error) {
	return httpserver.ValidateOutboundURL(raw)
}

func isRemoteOrTriad(ref string) bool {
	return httpserver.IsRemoteOrTriad(ref)
}

func isForbiddenLocalRef(ref string) bool {
	return httpserver.IsForbiddenLocalRef(ref)
}
