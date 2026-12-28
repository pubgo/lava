package running

import (
	"fmt"
	"os"
	"strings"
)

const (
	// DefaultDebugPort is the default local bind port for /debug endpoints.
	DefaultDebugPort = 6060
)

// HttpListenAddr returns the local HTTP bind address.
// --http-addr (or HTTP_ADDR) overrides; otherwise the global --http-port flag is used.
func HttpListenAddr() string {
	if v := strings.TrimSpace(HttpAddr.Value()); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("HTTP_ADDR")); v != "" {
		return v
	}
	return ":" + HttpPort.String()
}

// GrpcListenAddr returns the gRPC bind address.
// --grpc-addr (or GRPC_ADDR) overrides; otherwise the global --grpc-port flag is used.
func GrpcListenAddr() string {
	if v := strings.TrimSpace(GrpcAddr.Value()); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("GRPC_ADDR")); v != "" {
		return v
	}
	return ":" + GrpcPort.String()
}

// DebugListenAddr returns the local bind address for /debug endpoints.
// DEBUG_ADDR overrides; otherwise DEBUG_PORT or DefaultDebugPort is used.
func DebugListenAddr() string {
	if v := strings.TrimSpace(os.Getenv("DEBUG_ADDR")); v != "" {
		return v
	}
	port := strings.TrimSpace(os.Getenv("DEBUG_PORT"))
	if port == "" {
		return fmt.Sprintf(":%d", DefaultDebugPort)
	}
	if strings.HasPrefix(port, ":") {
		return port
	}
	return ":" + port
}
