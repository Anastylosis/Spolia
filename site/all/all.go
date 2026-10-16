// Package all registers every site handler. Import it for its side effect:
//
//	import _ "github.com/Anastylosis/MSD/site/all"
//
// A new handler is added here as well as in its own package, so programs
// built on msd pick it up without listing sites themselves.
package all

import (
	// Each handler registers itself with site.Register from init.
	_ "github.com/Anastylosis/MSD/site/bunkr"
	_ "github.com/Anastylosis/MSD/site/coomerfans"
	_ "github.com/Anastylosis/MSD/site/cyberdrop"
	_ "github.com/Anastylosis/MSD/site/filester"
	_ "github.com/Anastylosis/MSD/site/gofile"
	_ "github.com/Anastylosis/MSD/site/instagram"
	_ "github.com/Anastylosis/MSD/site/kemono"
	_ "github.com/Anastylosis/MSD/site/pixeldrain"
	_ "github.com/Anastylosis/MSD/site/redgifs"
	_ "github.com/Anastylosis/MSD/site/turbo"
)
