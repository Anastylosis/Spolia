// Package all registers every site handler. Import it for its side effect:
//
//	import _ "github.com/Anastylosis/Spolia/site/all"
//
// A new handler is added here as well as in its own package, so programs
// built on spolia pick it up without listing sites themselves.
package all

import (
	// Each handler registers itself with site.Register from init.
	_ "github.com/Anastylosis/Spolia/site/bunkr"
	_ "github.com/Anastylosis/Spolia/site/coomerfans"
	_ "github.com/Anastylosis/Spolia/site/cyberdrop"
	_ "github.com/Anastylosis/Spolia/site/cyberfile"
	_ "github.com/Anastylosis/Spolia/site/erome"
	_ "github.com/Anastylosis/Spolia/site/filester"
	_ "github.com/Anastylosis/Spolia/site/gofile"
	_ "github.com/Anastylosis/Spolia/site/goonbox"
	_ "github.com/Anastylosis/Spolia/site/instagram"
	_ "github.com/Anastylosis/Spolia/site/kemono"
	_ "github.com/Anastylosis/Spolia/site/pixeldrain"
	_ "github.com/Anastylosis/Spolia/site/pornnerd"
	_ "github.com/Anastylosis/Spolia/site/redgifs"
	_ "github.com/Anastylosis/Spolia/site/simpcity"
	_ "github.com/Anastylosis/Spolia/site/turbo"
)
