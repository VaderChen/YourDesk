//go:build linux || (darwin && !cgo)

package filetransfer

import "os"

func reclaimableSpace(*os.File) uint64 { return 0 }
