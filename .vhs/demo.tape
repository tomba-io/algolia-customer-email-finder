# VHS tape for tomba-algolia demo GIF
# Prereq (export creds in your shell first):
#   set -a; source ../../.env; set +a
# Render from the repo root:
#   vhs .vhs/demo.tape
# Output: docs/demo.gif

Output docs/demo.gif

Set Shell "bash"
Set FontSize 16
Set Width 1280
Set Height 760
Set Padding 24
Set Theme "Catppuccin Mocha"
Set TypingSpeed 20ms

# Hidden setup — load creds into this shell
Hide
Type 'set -a; . ../../.env; set +a; clear'
Enter
Sleep 300ms
Show

# Confirm the domain runs Algolia, then find its emails:
Type './tomba-algolia vercel.com'
Enter
Sleep 8s
