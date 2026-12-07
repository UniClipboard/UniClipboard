Existing Cask update verification:

- [x] The submission follows the [recommended upstream release channel](https://docs.brew.sh/Acceptable-Casks#default-and-alternative-release-channels).
- [x] `brew audit --cask --online <cask>` is error-free.
- [x] `brew style --cask <cask>` reports no offenses.
- [x] `brew install --cask <cask>` and `brew uninstall --cask <cask>` work in a temporary app directory.

-----

- [x] I did not use AI/LLM to create this PR, or I disclosed the tool/model below and reviewed its output, including [`zap` stanza](https://docs.brew.sh/Cask-Cookbook#stanza-zap) paths; every commit has a human author or co-author and I will answer maintainer questions and review comments myself without AI/LLM.

OpenAI Codex assisted with the package release workflow. CI checks the released DMG hashes, Homebrew style, online audit, Stable Desktop livecheck, and installation and uninstallation on the exact Cask. The maintainer reviewed the Cask and approved the submission.
