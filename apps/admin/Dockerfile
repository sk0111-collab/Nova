# Build context is the repository root:
#   docker build -f apps/admin/Dockerfile \
#     --build-arg NEXT_PUBLIC_API_URL=https://api.nova.example \
#     -t nova-admin .
#
# The admin app is a separate Next.js application with a separate auth cookie
# and a separate origin (Section 12.4).

FROM node:24-bookworm-slim AS build
ENV NEXT_TELEMETRY_DISABLED=1
RUN npm install --global pnpm@12.16.1 && npm cache clean --force
WORKDIR /repo

COPY pnpm-lock.yaml pnpm-workspace.yaml package.json ./
COPY apps/web/package.json apps/web/
COPY apps/admin/package.json apps/admin/
COPY apps/mobile/package.json apps/mobile/
COPY packages/crypto/package.json packages/crypto/
COPY packages/api-client/package.json packages/api-client/
COPY packages/ui-tokens/package.json packages/ui-tokens/
RUN pnpm install --frozen-lockfile --filter admin...

COPY . .
ARG NEXT_PUBLIC_API_URL
ENV NEXT_PUBLIC_API_URL=$NEXT_PUBLIC_API_URL
RUN pnpm --filter admin build

FROM node:24-bookworm-slim AS runtime
ENV NODE_ENV=production \
    NEXT_TELEMETRY_DISABLED=1 \
    PORT=3001
RUN npm install --global pnpm@12.16.1 && npm cache clean --force
WORKDIR /repo
COPY --from=build /repo ./
USER node
EXPOSE 3001
CMD ["pnpm", "--filter", "admin", "start"]
