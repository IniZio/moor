FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS sdk
RUN apt-get update && apt-get install -y --no-install-recommends openjdk-21-jre-headless curl unzip ca-certificates && rm -rf /var/lib/apt/lists/*
ARG CMDLINE_TOOLS=13114758
ARG CMDLINE_TOOLS_SHA256=7ec965280a073311c339e571cd5de778b9975026cfcbe79f2b1cdcb1e15317ee
ARG EMULATOR=37.3.10 PLATFORM_TOOLS=37.0.3 SYSTEM_IMAGE=2
ENV ANDROID_HOME=/opt/android-sdk PATH=/opt/android-sdk/cmdline-tools/latest/bin:$PATH
# sdkmanager installs only the newest revision, so the build fails when Google moves on instead of changing a tagged image.
RUN curl -fsSLo /tmp/t.zip https://dl.google.com/android/repository/commandlinetools-linux-${CMDLINE_TOOLS}_latest.zip \
 && echo "${CMDLINE_TOOLS_SHA256}  /tmp/t.zip" | sha256sum -c - && mkdir -p $ANDROID_HOME/cmdline-tools && unzip -q /tmp/t.zip -d $ANDROID_HOME/cmdline-tools \
 && mv $ANDROID_HOME/cmdline-tools/cmdline-tools $ANDROID_HOME/cmdline-tools/latest && rm /tmp/t.zip \
 && yes | sdkmanager --licenses >/dev/null && sdkmanager --install platform-tools emulator "system-images;android-36;default;x86_64" >/dev/null \
 && sdkmanager --list_installed 2>/dev/null | tr -s ' ' | tee /tmp/installed \
 && grep -q "^ emulator | ${EMULATOR} |" /tmp/installed && grep -q "^ platform-tools | ${PLATFORM_TOOLS} |" /tmp/installed \
 && grep -q "^ system-images;android-36;default;x86_64 | ${SYSTEM_IMAGE} |" /tmp/installed \
 && echo no | avdmanager create avd -n moor -k "system-images;android-36;default;x86_64" -d pixel_6

FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
RUN apt-get update && apt-get install -y --no-install-recommends libpulse0 libnss3 libxcomposite1 libxcursor1 libxi6 libxtst6 libasound2t64 \
      libgl1 libegl1 libx11-6 libx11-xcb1 libxcb1 libxkbcommon0 libxkbcommon-x11-0 libxcb-icccm4 libxcb-image0 libxcb-keysyms1 libxcb-randr0 \
      libxcb-render-util0 libxcb-shape0 libxcb-xfixes0 libxcb-xinerama0 libxcb-xkb1 libxcb-cursor0 libxdamage1 libxrandr2 libfontconfig1 \
      libdbus-1-3 libxkbfile1 libice6 libsm6 libpcre2-16-0 x11-utils procps && rm -rf /var/lib/apt/lists/*
ENV ANDROID_HOME=/opt/android-sdk ANDROID_SDK_ROOT=/opt/android-sdk PATH=/opt/android-sdk/emulator:/opt/android-sdk/platform-tools:$PATH
COPY --from=sdk /opt/android-sdk/emulator /opt/android-sdk/emulator
COPY --from=sdk /opt/android-sdk/platform-tools /opt/android-sdk/platform-tools
COPY --from=sdk /opt/android-sdk/system-images /opt/android-sdk/system-images
COPY --from=sdk /root/.android /root/.android
RUN printf '%s\n' hw.keyboard=yes hw.gpu.enabled=yes hw.gpu.mode=software >>/root/.android/avd/moor.avd/config.ini \
 && mkdir -p '/root/.config/Android Open Source Project' && printf '[set]\ncrashReportPreference=2\n' >'/root/.config/Android Open Source Project/Emulator.conf'
COPY VERSION /etc/moor-phone-version
COPY --chmod=755 phone-run /usr/local/bin/
ENTRYPOINT ["/usr/local/bin/phone-run"]
