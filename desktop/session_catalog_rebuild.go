package main

import (
	"errors"

)

var (
	errSessionCatalogStopTimeout = errors.New("session catalog did not stop before the rebuild deadline")
	errSessionCatalogPanic       = errors.New("session catalog rebuild failed unexpectedly")
)






