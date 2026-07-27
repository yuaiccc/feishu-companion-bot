//go:build !darwin

package island

import "context"

func startPlatform(context.Context) Publisher {
	return Noop()
}
