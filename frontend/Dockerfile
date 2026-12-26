FROM node:24-alpine AS build
WORKDIR /web
COPY package.json package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --prefer-offline --ignore-scripts --no-audit --no-fund
COPY . .
RUN npm run build

FROM nginx:1.28-alpine
ENV GAME_ASSET_ORIGIN=http://127.0.0.1:8081 \
    NGINX_ENVSUBST_OUTPUT_DIR=/usr/share/nginx/html \
    NGINX_ENVSUBST_FILTER=^GAME_ASSET_ORIGIN$
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /web/dist /usr/share/nginx/html
COPY --from=build /web/dist/index.html /etc/nginx/templates/index.html.template
EXPOSE 80
