# SPDX-License-Identifier: MIT
#
# TunFlow OpenWrt package definition.
#
# Builds the single `tunflow` binary with the WebUI embedded (`-tags embedweb`)
# and installs the procd init script, default UCI configuration and a small
# cleanup helper. Mihomo is deliberately NOT a package dependency: TunFlow
# downloads, verifies and updates its own core at runtime.
#
# The Go/Web source is pinned to the M1/MVP commit below. The prebuilt WebUI
# archive committed in files/ is produced from the same web/ source tree; a
# CI build refreshes it from the checked-out branch before SDK compilation.

include $(TOPDIR)/rules.mk

PKG_NAME:=tunflow
PKG_VERSION:=0.1.0_alpha1
PKG_RELEASE:=1
TUNFLOW_VERSION:=0.1.0-alpha.1

PKG_SOURCE:=tunflow-$(PKG_VERSION).tar.gz
PKG_SOURCE_URL:=https://codeload.github.com/sumce/tunflow/tar.gz/27f850bac89f4040afb9aa19edea392d3d9ce848?
PKG_HASH:=442d46209e9b9ed8eb3e2c53a4558f83b602cce7705b6ecd51ed585ec59b8a68
PKG_BUILD_DIR:=$(BUILD_DIR)/tunflow-27f850bac89f4040afb9aa19edea392d3d9ce848

PKG_LICENSE:=MIT
PKG_LICENSE_FILES:=LICENSE
PKG_MAINTAINER:=TunFlow contributors

PKG_BUILD_PARALLEL:=1
PKG_BUILD_FLAGS:=no-mips16

include $(INCLUDE_DIR)/package.mk

# The OpenWrt 25.12 packages feed ships Go 1.27.1 while this repository
# requires Go 1.27.5. The build therefore uses the host Go selected by CI (or
# any Go >= 1.27.5 in PATH); the OpenWrt SDK still produces the package.
TUNFLOW_GO?=go

define Package/tunflow
  SECTION:=net
  CATEGORY:=Network
  TITLE:=TunFlow single-interface TUN proxy manager
  URL:=https://github.com/sumce/tunflow
  DEPENDS:=+ca-bundle +firewall4 +ip-full +kmod-tun
endef

define Package/tunflow/description
  TunFlow is a single-interface TUN proxy manager for OpenWrt. It downloads,
  verifies and runs the Mihomo core itself, manages one IPv4 TCP LAN source
  through an authorized SOCKS5 exit, and keeps policy routing and nftables
  rules under its own ownership. The Controller listens on loopback only.
endef

define Package/tunflow/conffiles
/etc/config/tunflow
endef

WEB_DIST_FILE:=tunflow-web-dist-$(TUNFLOW_VERSION).tar.gz

define Build/Prepare
	$(call Build/Prepare/Default)
	@[ -f ./files/$(WEB_DIST_FILE) ] || { \
		echo "ERROR: ./files/$(WEB_DIST_FILE) is missing; build the WebUI and refresh the archive from the same source commit."; \
		false; \
	}
	gzip -dc ./files/$(WEB_DIST_FILE) | $(HOST_TAR) -C $(PKG_BUILD_DIR) $(TAR_OPTIONS)
	@[ -f $(PKG_BUILD_DIR)/web/dist/index.html ] || { \
		echo "ERROR: $(WEB_DIST_FILE) did not unpack to web/dist/index.html; expected top-level web/dist/ in the archive."; \
		false; \
	}
endef

define Build/Compile
	cd $(PKG_BUILD_DIR) && \
		CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
		$(TUNFLOW_GO) build -trimpath -buildvcs=false -tags embedweb \
			-ldflags "-s -w -X main.version=$(TUNFLOW_VERSION)" \
			-o tunflow ./cmd/tunflow
endef

define Package/tunflow/install
	$(INSTALL_DIR) $(1)/usr/bin
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/tunflow $(1)/usr/bin/tunflow

	$(INSTALL_DIR) $(1)/etc/init.d
	$(INSTALL_BIN) ./files/tunflow.init $(1)/etc/init.d/tunflow

	$(INSTALL_DIR) $(1)/etc/config
	$(INSTALL_CONF) ./files/tunflow.config $(1)/etc/config/tunflow

	$(INSTALL_DIR) $(1)/usr/lib/tunflow
	$(INSTALL_BIN) ./files/tunflow-cleanup.sh $(1)/usr/lib/tunflow/cleanup.sh
endef

define Package/tunflow/prerm
#!/bin/sh
if [ -z "$${IPKG_INSTROOT}" ]; then
	[ -f /etc/config/tunflow ] && cp -p /etc/config/tunflow /tmp/tunflow.config.prerm
	[ -x /etc/init.d/tunflow ] && /etc/init.d/tunflow stop
	[ -x /usr/lib/tunflow/cleanup.sh ] && /usr/lib/tunflow/cleanup.sh
fi
exit 0
endef

define Package/tunflow/postrm
#!/bin/sh
if [ -z "$${IPKG_INSTROOT}" ] && [ ! -f /etc/config/tunflow ] && [ -f /tmp/tunflow.config.prerm ]; then
	mkdir -p /etc/config
	cp -p /tmp/tunflow.config.prerm /etc/config/tunflow
fi
rm -f /tmp/tunflow.config.prerm
exit 0
endef

$(eval $(call BuildPackage,tunflow))
