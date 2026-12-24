// Build-time Expo config. Keeps everything in app.json verbatim and injects
// environment-driven API/media origins for standalone APK builds.
const appJson = require('./app.json');

const extra = {};
if (process.env.NOVA_API_URL) {
  extra.apiUrl = process.env.NOVA_API_URL;
}
if (process.env.NOVA_PUBLIC_MEDIA_URL) {
  extra.publicMediaUrl = process.env.NOVA_PUBLIC_MEDIA_URL;
}

module.exports = {
  expo: {
    ...appJson.expo,
    ...(Object.keys(extra).length > 0 ? { extra } : {}),
  },
};
