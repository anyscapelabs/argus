package tui

var thinkingWords = []string{
	"Cucumbulating",
	"Cooking",
	"Rizzing the code",
	"Percolating",
	"Synthesizing",
	"Ruminating",
	"Marinating",
	"Cogitating",
	"Conjuring",
	"Flibbertigibbeting",
	"Noodling",
	"Scheming",
	"Whirring",
	"Untangling",
	"Forging",
	"Hatching",
	"Simmering",
	"Wrangling",
	"Brewing",
	"Polishing",
	"Spelunking",
	"Riffing",
	"Knitting",
	"Soldering",
	"Sketching",
	"Distilling",
	"Recombobulating",
	"Thinking",
	"Working",
	"Compiling thoughts",
	"Sharpening tools",
	"Connecting dots",
	"Reading the room",
	"Tracing edges",
	"Poking at it",
	"Re-reading",
	"Double-checking",
	"Assembling",
	"Gilding",
	"Tinkering",
}

func thinkingWord(tick int) string {
	if len(thinkingWords) == 0 {
		return "Thinking"
	}
	return thinkingWords[tick%len(thinkingWords)]
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func spinner(tick int) string { return spinnerFrames[tick%len(spinnerFrames)] }
