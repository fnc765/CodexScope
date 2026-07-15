//go:build !windows && !darwin && !linux

package main

import "fmt"

func openBrowser(url string) error {
	return fmt.Errorf("automatic browser launch is not supported on this platform")
}
