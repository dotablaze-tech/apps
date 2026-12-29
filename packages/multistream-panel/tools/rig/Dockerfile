# Throwaway OBS with the real plugins. Build context: the folder up.sh downloads into.
FROM ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
  xvfb xauth xdotool imagemagick libgl1-mesa-dri fonts-dejavu-core
COPY *.deb /tmp/debs/
RUN apt-get install -y --no-install-recommends /tmp/debs/*.deb
# The official OBS package looks under /usr/local; the plugin packages install under /usr.
RUN mkdir -p /usr/local/lib/x86_64-linux-gnu/obs-modules/plugins /usr/local/share/obs/obs-modules/plugins \
  && cp /usr/lib/x86_64-linux-gnu/obs-plugins/*.so /usr/local/lib/x86_64-linux-gnu/obs-modules/plugins/ \
  && cp -r /usr/share/obs/obs-plugins/. /usr/local/share/obs/obs-modules/plugins/ \
  && mkdir -m 777 /home/obs
ENV HOME=/home/obs
USER 1000
# Throwaway: up.sh waits on the OBS log itself.
HEALTHCHECK NONE
