//go:build kadi_debug

package app

import "os"

// debug turns on the developer tools of the page. Programs built for testing
// can also be driven from outside, with the port in KADI_DEBUG_PORT.
const debug = true

func init() {
	if port := os.Getenv("KADI_DEBUG_PORT"); port != "" {
		browserArguments = append(browserArguments, "--remote-debugging-port="+port)
	}
}
