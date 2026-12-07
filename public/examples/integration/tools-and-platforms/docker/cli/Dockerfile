FROM ubuntu

WORKDIR /workspace

# Install EnvKey CLI (fork Go build, signature-verified installer)
RUN apt-get update && apt-get install -y curl minisign ca-certificates \
  && rm -rf /var/lib/apt/lists/*
RUN curl -fsSL https://raw.githubusercontent.com/adebisi-fa/env-k/main/public/app/client/cli/install.sh | bash

# Start app with latest environment
CMD  envkey set another-app development DOCKER_CLI_VAR=$VAL && envkey set db-connection-checker development DOCKER_CLI_VAR=$VAL && envkey commit
