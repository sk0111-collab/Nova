# Mobile (React Native / Expo)

## Android debug APK (preferred on low-resource Windows hosts)

Do **not** build all ABIs locally or boot the Android emulator on low-memory machines (emulator can consume 1.5–2 GB RAM). Use the CI-built debug APK and a physical device.

### 1) Build/download from GitHub Actions

- Workflow: `.github/workflows/mobile-android-apk.yml` (runs on `ubuntu-latest`, builds `assembleDebug`, uploads artifact `nova-mobile-debug-apk`).
- Trigger via GitHub Actions UI (workflow_dispatch) or by pushing a branch.
- Download the artifact ZIP and extract `app-debug.apk` to `F:\` (or another known path).

### 2) Install on a physical Android phone (USB)

```powershell
adb devices
adb install -r F:\app-debug.apk
```

If multiple devices are connected, target one with `adb -s <serial> install -r F:\app-debug.apk`.

### 3) Run verification

- Auth: `powershell -ExecutionPolicy Bypass -File apps/mobile/scripts/verify-auth.ps1`
- Settings: `powershell -ExecutionPolicy Bypass -File apps/mobile/scripts/verify-settings.ps1`
- Manual messaging checklist: `apps/mobile/MANUAL_P8.md`

> iOS simulator verification is deferred on Windows (see ADR-004 / project notes); run iOS checks on macOS.

## Local Windows fallback (only if CI APK is unavailable)

Use this only for a targeted local build. It avoids the known react-native-worklets CMake dirty-`build.ninja` loop and reduces memory pressure.

1. Delete stale CMake caches:

```powershell
Remove-Item -Recurse -Force apps/mobile/android/app/.cxx -ErrorAction SilentlyContinue
Remove-Item -Recurse -Force node_modules/react-native-worklets/android/.cxx -ErrorAction SilentlyContinue
```

2. Build a single ABI with constrained Gradle memory:

```powershell
cd apps/mobile/android
.\gradlew assembleDebug -PreactNativeArchitectures=arm64-v8a "-Dorg.gradle.jvmargs=-Xmx1536m -XX:MaxMetaspaceSize=384m" --max-workers=1 --no-daemon
```

3. Install the resulting APK from `apps/mobile/android/app/build/outputs/apk/debug/` to a physical device (preferred) or an already-running emulator.

## Notes

- Do not boot `nova_pixel_7` AVD on 4GB-class hosts unless necessary.
- P6-T1/T4/T5 and P8-T9 require on-device/manual evidence; code/tests alone are not sufficient.
