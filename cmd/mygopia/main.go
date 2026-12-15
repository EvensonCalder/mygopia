// @scope.file cmd.main
// @hash sha256:b45a342bb064c5f6
// @implements spec.architecture sha256:4ebf85bc431921b3
// @ref default app.core sha256:5bef555fd02e3652
// Desktop executable entrypoint launching the Mygopia UI application loop.

package main

import (
	"log"

	"mygopia/internal/app"
)

func main() {
	if err := app.RunDesktop(); err != nil {
		log.Fatal(err)
	}
}
