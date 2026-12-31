//go:build !darwin || !cgo

package main

import "github.com/hajimehoshi/ebiten/v2"

func shareSurface(nativePicture) nativePicture       { return nil }
func writeSurface(*ebiten.Image, nativePicture) bool { return false }
