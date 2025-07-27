#!/bin/bash

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

echo "Setting up Claude Usage Tracker..."

# Build the Go server
echo "Building Go server..."
cd "$SCRIPT_DIR" && go build -o ./bin/claude-tracker .
if [ $? -ne 0 ]; then
    echo "Failed to build usage tracker"
    exit 1
fi

# Detect the shell
SHELL_NAME=$(basename "$SHELL")
SHELL_RC=""

case "$SHELL_NAME" in
    bash)
        SHELL_RC="$HOME/.bashrc"
        ;;
    zsh)
        SHELL_RC="$HOME/.zshrc"
        ;;
    fish)
        SHELL_RC="$HOME/.config/fish/config.fish"
        ;;
    *)
        echo "Unknown shell: $SHELL_NAME"
        echo "Please manually add the following alias to your shell configuration:"
        echo "alias claude='$SCRIPT_DIR/claude-wrapper.sh'"
        exit 0
        ;;
esac

# Add alias to shell configuration
ALIAS_LINE="alias claude='$SCRIPT_DIR/claude-wrapper.sh'"

if grep -q "claude-wrapper.sh" "$SHELL_RC" 2>/dev/null; then
    echo "Claude alias already exists in $SHELL_RC"
else
    echo "" >> "$SHELL_RC"
    echo "# Claude usage tracker" >> "$SHELL_RC"
    echo "$ALIAS_LINE" >> "$SHELL_RC"
    echo "Added claude alias to $SHELL_RC"
fi

echo ""
echo "Setup complete!"
echo ""
echo "To start using the usage tracker, either:"
echo "  1. Restart your terminal, or"
echo "  2. Run: source $SHELL_RC"
echo ""
echo "Then use 'claude' as normal, and usage will be tracked to:"
echo "  ~/claude-code-usage/usage.db"
