# syntax directive intentionally omitted: no unpinned frontend image.
# Build arguments come from tooling/container-base.env and tooling/versions.env, read by
# the build script; no version or checksum is hard-coded here except through those files.
ARG BASE_IMAGE=debian:bookworm-slim
ARG BASE_IMAGE_INDEX_DIGEST

FROM ${BASE_IMAGE}@${BASE_IMAGE_INDEX_DIGEST} AS fetch
ARG DEBIAN_SNAPSHOT_DEBIAN
ARG DEBIAN_SNAPSHOT_SECURITY
ARG APT_CA_CERTIFICATES_VERSION
ARG APT_CURL_VERSION
ARG TEMURIN_LINUX_X64_URL
ARG TEMURIN_LINUX_X64_SHA256
ARG DPM_LINUX_AMD64_URL
ARG DPM_LINUX_AMD64_SHA256
ARG TEMURIN_LINUX_AARCH64_URL
ARG TEMURIN_LINUX_AARCH64_SHA256
ARG DPM_LINUX_ARM64_URL
ARG DPM_LINUX_ARM64_SHA256
# TARGETARCH is set by BuildKit to the architecture being built (amd64 or arm64).
ARG TARGETARCH
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
# ldconfig writes inode numbers, change times and device ids into
# /var/cache/ldconfig/aux-cache. Those values differ between builds.
# apt and dpkg write the build time into /var/log/apt, /var/log/dpkg.log and
# /var/log/alternatives.log. Those lines are file content, so rewriting file
# timestamps does not make them stable. Remove the logs after the install.
RUN printf '%s\n' \
      "deb [check-valid-until=no] http://snapshot.debian.org/archive/debian/${DEBIAN_SNAPSHOT_DEBIAN} bookworm main" \
      "deb [check-valid-until=no] http://snapshot.debian.org/archive/debian-security/${DEBIAN_SNAPSHOT_SECURITY} bookworm-security main" \
      > /etc/apt/sources.list \
 && rm -f /etc/apt/sources.list.d/debian.sources \
 && apt-get update \
 && apt-get install -y --no-install-recommends \
      "ca-certificates=${APT_CA_CERTIFICATES_VERSION}" "curl=${APT_CURL_VERSION}" \
 && rm -rf /var/lib/apt/lists/* \
 && rm -rf /var/log/apt /var/log/dpkg.log /var/log/alternatives.log \
 && rm -f /var/cache/ldconfig/aux-cache
COPY release/ /release/
# Select the JDK, dpm and cdx archive for the architecture being built.
# linux/amd64 uses the same URLs, hashes and archive name as before.
RUN cd /release && sha256sum -c --ignore-missing SHA256SUMS \
 && mkdir -p /out/jdk /out/dpm /out/cdx \
 && case "${TARGETARCH}" in \
      amd64) jdk_url="${TEMURIN_LINUX_X64_URL}"; jdk_sha="${TEMURIN_LINUX_X64_SHA256}"; dpm_url="${DPM_LINUX_AMD64_URL}"; dpm_sha="${DPM_LINUX_AMD64_SHA256}"; cdx_arch=linux_amd64 ;; \
      arm64) jdk_url="${TEMURIN_LINUX_AARCH64_URL}"; jdk_sha="${TEMURIN_LINUX_AARCH64_SHA256}"; dpm_url="${DPM_LINUX_ARM64_URL}"; dpm_sha="${DPM_LINUX_ARM64_SHA256}"; cdx_arch=linux_arm64 ;; \
      *) echo "unsupported TARGETARCH: ${TARGETARCH}" >&2; exit 1 ;; \
    esac \
 && curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL -o /tmp/jdk.tgz "${jdk_url}" \
 && echo "${jdk_sha}  /tmp/jdk.tgz" | sha256sum -c - \
 && tar -xzf /tmp/jdk.tgz -C /out/jdk \
 && curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL -o /tmp/dpm.tgz "${dpm_url}" \
 && echo "${dpm_sha}  /tmp/dpm.tgz" | sha256sum -c - \
 && tar -xzf /tmp/dpm.tgz -C /out/dpm \
 && tar -xzf /release/cdx_*_${cdx_arch}.tar.gz -C /out/cdx --strip-components=1 \
 && sha256sum /out/dpm/dpm | cut -d' ' -f1 > /out/dpm.sha256

# Files copied from the build context keep the modification time they had on
# the build host. rewrite-timestamp=true lowers a modification time that is
# later than SOURCE_DATE_EPOCH to SOURCE_DATE_EPOCH, but it keeps a
# modification time that is earlier. Copy the context files into this stage
# and set every modification time there to SOURCE_DATE_EPOCH, so the layers
# copied into the final image do not depend on host modification times.
# This stage is not part of the final image.
FROM ${BASE_IMAGE}@${BASE_IMAGE_INDEX_DIGEST} AS ctx-normalize
ARG SOURCE_DATE_EPOCH
COPY ci.sh /ctx/ci.sh
COPY tooling/versions.env tooling/daml-sdk.digests /ctx/tooling/
COPY tooling/canton-dx-sdk-setup /ctx/tooling/canton-dx-sdk-setup
COPY container/TEMURIN-SOURCE.txt /ctx/container/TEMURIN-SOURCE.txt
RUN test -n "${SOURCE_DATE_EPOCH}"  && find /ctx -exec touch -h -d "@${SOURCE_DATE_EPOCH}" -- {} +

FROM ${BASE_IMAGE}@${BASE_IMAGE_INDEX_DIGEST}
ARG DEBIAN_SNAPSHOT_DEBIAN
ARG DEBIAN_SNAPSHOT_SECURITY
ARG APT_CA_CERTIFICATES_VERSION
ARG APT_CURL_VERSION
ARG APT_PYTHON3_VERSION
ARG APT_PYTHON3_11_VERSION
ARG VERSION
ARG REVISION
ARG CREATED
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
# ldconfig writes inode numbers, change times and device ids into
# /var/cache/ldconfig/aux-cache. Those values differ between builds.
# apt and dpkg write the build time into /var/log/apt, /var/log/dpkg.log and
# /var/log/alternatives.log. Those lines are file content, so rewriting file
# timestamps does not make them stable. Remove the logs after the install.
RUN printf '%s\n' \
      "deb [check-valid-until=no] http://snapshot.debian.org/archive/debian/${DEBIAN_SNAPSHOT_DEBIAN} bookworm main" \
      "deb [check-valid-until=no] http://snapshot.debian.org/archive/debian-security/${DEBIAN_SNAPSHOT_SECURITY} bookworm-security main" \
      > /etc/apt/sources.list \
 && rm -f /etc/apt/sources.list.d/debian.sources \
 && apt-get update \
 && apt-get install -y --no-install-recommends \
      "ca-certificates=${APT_CA_CERTIFICATES_VERSION}" \
      "curl=${APT_CURL_VERSION}" \
      "python3=${APT_PYTHON3_VERSION}" \
 && rm -rf /var/lib/apt/lists/* \
 && test "$(dpkg-query -W -f='${Version}' ca-certificates)" = "${APT_CA_CERTIFICATES_VERSION}" \
 && test "$(dpkg-query -W -f='${Version}' curl)" = "${APT_CURL_VERSION}" \
 && test "$(dpkg-query -W -f='${Version}' python3)" = "${APT_PYTHON3_VERSION}" \
 && test "$(dpkg-query -W -f='${Version}' python3.11)" = "${APT_PYTHON3_11_VERSION}" \
 && rm -rf /var/log/apt /var/log/dpkg.log /var/log/alternatives.log \
 && rm -f /var/cache/ldconfig/aux-cache

# Layout. /opt/canton-dx is the ci.sh ROOT: ci.sh and tooling/ sit together, owned by root,
# not writable by the runtime user.
COPY --from=fetch /out/jdk/jdk-21.0.13.1+2/ /opt/java/temurin-21.0.13.1+2/
COPY --from=fetch /out/dpm/dpm /opt/canton-dx/tools/dpm-1.1.3/dpm
COPY --from=fetch /out/dpm/LICENSE /opt/canton-dx/licenses/dpm/LICENSE
COPY --from=fetch /out/dpm.sha256 /opt/canton-dx/dpm.sha256
COPY --from=fetch /out/cdx/cdx /usr/local/bin/cdx
COPY --from=fetch /out/cdx/LICENSE /out/cdx/NOTICE /opt/canton-dx/licenses/canton-dx/
COPY --from=fetch /out/cdx/THIRD_PARTY_LICENSES/ /opt/canton-dx/licenses/canton-dx/THIRD_PARTY_LICENSES/
COPY --from=ctx-normalize /ctx/ci.sh /opt/canton-dx/ci.sh
COPY --from=ctx-normalize /ctx/tooling/versions.env /ctx/tooling/daml-sdk.digests /opt/canton-dx/tooling/
COPY --from=ctx-normalize /ctx/tooling/canton-dx-sdk-setup /usr/local/bin/canton-dx-sdk-setup
COPY --from=ctx-normalize /ctx/container/TEMURIN-SOURCE.txt /opt/canton-dx/licenses/temurin/TEMURIN-SOURCE.txt
ARG TARGETARCH
# The committed notice names the linux x64 JDK. On linux/arm64 only, name the
# aarch64 JDK instead. On linux/amd64 the file is left byte-identical.
RUN if [ "${TARGETARCH}" = arm64 ]; then \
      sed -i 's/Eclipse Temurin 21.0.13.1+2 (linux x64)/Eclipse Temurin 21.0.13.1+2 (linux aarch64)/' /opt/canton-dx/licenses/temurin/TEMURIN-SOURCE.txt \
      && grep -Fq 'Eclipse Temurin 21.0.13.1+2 (linux aarch64)' /opt/canton-dx/licenses/temurin/TEMURIN-SOURCE.txt; \
    elif [ "${TARGETARCH}" = amd64 ]; then \
      grep -Fq 'Eclipse Temurin 21.0.13.1+2 (linux x64)' /opt/canton-dx/licenses/temurin/TEMURIN-SOURCE.txt; \
    else \
      echo "unsupported TARGETARCH: ${TARGETARCH}" >&2; exit 1; \
    fi

# useradd records the day the cdx account was created in /etc/shadow.
# That day changes when the build date changes, so set it to 0.
RUN mkdir -p /opt/canton-dx/tools/bin /opt/canton-dx/curl-home \
 && chown -R root:root /opt/canton-dx /opt/java /usr/local/bin/cdx /usr/local/bin/canton-dx-sdk-setup \
 && chmod -R go-w /opt/canton-dx /opt/java \
 && chmod 0755 /usr/local/bin/cdx /usr/local/bin/canton-dx-sdk-setup \
 && groupadd --gid 10001 cdx \
 && useradd --uid 10001 --gid 10001 --home-dir /var/lib/cdx --no-create-home --shell /usr/sbin/nologin cdx \
 && sed -i -E 's/^(cdx:[^:]*:)[0-9]*:/\10:/' /etc/shadow \
 && if [ -f /etc/shadow- ]; then sed -i -E 's/^(cdx:[^:]*:)[0-9]*:/\10:/' /etc/shadow-; fi \
 && mkdir -p /var/lib/cdx/.dpm /work \
 && chown root:root /opt/canton-dx/curl-home && chmod 0555 /opt/canton-dx/curl-home \
 && chown 10001:10001 /var/lib/cdx /var/lib/cdx/.dpm /work \
 && chmod 0711 /var/lib/cdx \
 && chmod 0700 /var/lib/cdx/.dpm \
 && { find / -xdev \( -type f -o -type d \) -perm /6000 -exec chmod a-s {} + || true; } \
 && test -z "$(find / -xdev -perm /6000 -print -quit)"

# Runtime environment (M1, L1). dpm is on PATH only at the ci.sh dpm_bin path
# $CDX_TOOLS_DIR/dpm-1.1.3 (the ci.sh dpm_bin function); ci.sh fails if another dpm is on PATH.
ENV CDX_TOOLS_DIR=/opt/canton-dx/tools \
    DPM_HOME=/var/lib/cdx/.dpm \
    DPM_AUTO_INSTALL=false \
    JAVA_HOME=/opt/java/temurin-21.0.13.1+2 \
    JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics \
    PATH=/opt/java/temurin-21.0.13.1+2/bin:/opt/canton-dx/tools/dpm-1.1.3:/usr/local/bin:/usr/bin:/bin \
    HOME=/var/lib/cdx

LABEL org.opencontainers.image.source="https://github.com/spinnaker-wind/canton-dx" \
      org.opencontainers.image.url="https://github.com/spinnaker-wind/canton-dx" \
      org.opencontainers.image.title="canton-dx" \
      org.opencontainers.image.description="canton-dx with Eclipse Temurin JDK 21 and dpm 1.1.3; the Daml SDK 3.7.4 is installed on first use into a volume." \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}" \
      org.opencontainers.image.created="${CREATED}" \
      org.opencontainers.image.vendor="Spinnaker Wind"

USER 10001:10001
WORKDIR /work
ENTRYPOINT ["/usr/local/bin/cdx"]
CMD ["help"]
