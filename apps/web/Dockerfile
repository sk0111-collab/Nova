# Build context is the repository root:
#   docker build -f apps/web/Dockerfile \
#     --build-arg NEXT_PUBLIC_API_URL=https://api.nova.example \
#     -t nova-web .
#
# The runtime stage copies the installed workspace. Next.js is started by the
# package script so the nonce-based CSP in proxy.ts runs identically to local
# production (`pnpm --filter web start`).

FROM node:24-bookworm-slim AS build
ENV NEXT_TELEMETRY_DISABLED=1
RUN npm install --global pnpm@12.16.1 && npm cache clean --force
WORKDIR /repo

# Copy only the manifests first so dependency installation is cached.
COPY pnpm-lock.yaml pnpm-workspace.yaml package.json ./
COPY apps/web/package.json apps/web/
COPY apps/admin/package.json apps/admin/
COPY apps/mobile/package.json apps/mobile/
COPY packages/crypto/package.json packages/crypto/
COPY packages/api-client/package.json packages/api-client/
COPY packages/ui-tokens/package.json packages/ui-tokens/
RUN pnpm install --frozen-lockfile --filter web...

COPY . .
ARG NEXT_PUBLIC_API_URL
ARG NEXT_PUBLIC_MEDIA_ORIGIN
ARG NEXT_PUBLIC_PUBLIC_MEDIA_BUCKET=nova-public
ENV NEXT_PUBLIC_API_URL=$NEXT_PUBLIC_API_URL \
    NEXT_PUBLIC_MEDIA_ORIGIN=$NEXT_PUBLIC_MEDIA_ORIGIN \
    NEXT_PUBLIC_PUBLIC_MEDIA_BUCKET=$NEXT_PUBLIC_PUBLIC_MEDIA_BUCKET
RUN pnpm --filter web build

FROM node:24-bookworm-slim AS runtime
ENV NODE_ENV=production \
    NEXT_TELEMETRY_DISABLED=1 \
    PORT=3000
RUN npm install --global pnpm@12.16.1 && npm cache clean --force
WORKDIR /repo
COPY --from=build /repo ./
USER node
EXPOSE 3000
CMD ["pnpm", "--filter", "web", "start"]
