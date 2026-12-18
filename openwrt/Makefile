# SPDX-License-Identifier: MIT
#
# TunFlow OpenWrt package definition.
#
# Builds the single `tunflow` binary from the current repository checkout with
# the WebUI embedded (`-tags embedweb`), then installs the procd init script,
# default UCI configuration and the uninstall cleanup helper. Mihomo is
# deliberately NOT a package dependency: TunFlow downloads, verifies and updates
# its own core at runtime.
#
# The source is never downloaded from a pinned commit. Pass the checkout with
# OpenWrt's standard USE_SOURCE_DIR variable, for example:
#
#   make package/tunflow/compile USE_SOURCE_DIR=/path/to/tunflow
#
# web/dist must already be built from the same checkout. CI builds the WebUI
# immediately before compiling the package.

include $(TOPDIR)/rules.mk

PKG_NAME:=tunflow
PKG_VERSION:=0.1.0_alpha2
PKG_RELEASE:=13
TUNFLOW_VERSION:=0.1.0-alpha.2-r13
TUNFLOW_WEBUI_VERSION:=0.1.0-alpha.2-r13
TUNFLOW_PACKAGE_REVISION:=r13
# Recursive variables: these are expanded inside Build/Compile after the
# package checkout is available. CI can override the timestamp for reproducible
# builds without changing how an ordinary local package build is labelled.
TUNFLOW_COMMIT?=$(shell git -C "$(PKG_BUILD_DIR)" rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
TUNFLOW_BUILT_AT?=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)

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
TUNFLOW_GOARCH:=$(if $(filter aarch64,$(ARCH)),arm64,amd64)

define Package/tunflow
  SECTION:=net
  CATEGORY:=Network
  TITLE:=TunFlow visual TUN interface and proxy manager
  URL:=https://github.com/sumce/tunflow
  DEPENDS:=@(x86_64||aarch64) +ca-bundle +firewall4 +ip-full +kmod-tun
endef

define Package/tunflow/description
  TunFlow manages Mihomo, subscriptions and proxy nodes. Each native TUN
  interface has its own ordered rules and an explicit default action. OpenWrt selects
  ingress. Existing single-source IPv4 TCP configurations keep their scope.
  The Controller listens on loopback only.
endef

define Package/tunflow/conffiles
/etc/config/tunflow
endef

define Build/Prepare
	@[ -n "$(USE_SOURCE_DIR)" ] || { \
		echo "ERROR: TunFlow must be built from the current checkout; pass USE_SOURCE_DIR=/path/to/tunflow."; \
		false; \
	}
	$(call Build/Prepare/Default)
	@[ -f $(PKG_BUILD_DIR)/web/dist/index.html ] || { \
		echo "ERROR: $(PKG_BUILD_DIR)/web/dist/index.html is missing; build the WebUI from the same checkout first."; \
		false; \
	}
endef

define Build/Compile
	cd $(PKG_BUILD_DIR) && \
		CGO_ENABLED=0 GOOS=linux GOARCH=$(TUNFLOW_GOARCH) \
		$(TUNFLOW_GO) build -trimpath -buildvcs=false -tags embedweb \
			-ldflags "-s -w -X main.version=$(TUNFLOW_VERSION) -X main.webuiVersion=$(TUNFLOW_WEBUI_VERSION) -X main.packageRevision=$(TUNFLOW_PACKAGE_REVISION) -X main.commit=$(TUNFLOW_COMMIT) -X main.buildTime=$(TUNFLOW_BUILT_AT)" \
			-o tunflow ./cmd/tunflow
endef

define Package/tunflow/install
	$(INSTALL_DIR) $(1)/usr/bin
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/tunflow $(1)/usr/bin/tunflow

	$(INSTALL_DIR) $(1)/etc/init.d
	$(INSTALL_BIN) ./files/tunflow.init $(1)/etc/init.d/tunflow

	$(INSTALL_DIR) $(1)/etc/config
	$(INSTALL_CONF) ./files/tunflow.config $(1)/etc/config/tunflow

	$(INSTALL_DIR) $(1)/lib/netifd/proto
	$(INSTALL_BIN) ./files/tunflow-proto.sh $(1)/lib/netifd/proto/tunflow.sh
	$(INSTALL_DIR) $(1)/www/luci-static/resources/protocol
	$(INSTALL_DATA) ./files/tunflow.js $(1)/www/luci-static/resources/protocol/tunflow.js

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
