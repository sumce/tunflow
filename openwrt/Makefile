# SPDX-License-Identifier: MIT
#
# TunFlow OpenWrt package definition.
#
# !! DRAFT / NOT YET BUILDABLE !!
# This is an unverified packaging skeleton:
#   * there is no published source archive or pinned commit yet;
#   * there is no published prebuilt WebUI tarball yet;
#   * it has NOT been built, installed or run in an OpenWrt SDK / device.
# See openwrt/README.md for the blocker list and manual SDK verification steps.
#
# The package builds the single `tunflow` binary with the WebUI embedded
# (`-tags embedweb`) and installs the procd init script and default UCI config.
# Mihomo is deliberately NOT a dependency: TunFlow downloads, verifies and
# updates its own core at runtime.

include $(TOPDIR)/rules.mk

PKG_NAME:=tunflow
# TODO(release): keep in sync with the release tag and the default version in
# cmd/tunflow/main.go (currently "0.1.0-dev"); e.g. 0.1.0 for the first release.
PKG_VERSION:=0.1.0
PKG_RELEASE:=1

# ---------------------------------------------------------------------------
# Source pinning -- TODO(release)
# ---------------------------------------------------------------------------
# DRAFT: no public repository / tagged release is fixed yet. Replace
# PKG_SOURCE_URL with the final repository URL and pin PKG_SOURCE_VERSION to a
# full 40-character commit SHA (never a branch or tag). PKG_MIRROR_HASH is
# "skip" only to unblock local experiments; replace it with the real sha256
# (e.g. via `make package/tunflow/check FIXUP=1`) before release or CI use.
PKG_SOURCE_PROTO:=git
PKG_SOURCE_URL:=https://github.com/sumce/tunflow.git
PKG_SOURCE_VERSION:=TODO_REPLACE_WITH_FULL_COMMIT_SHA
PKG_MIRROR_HASH:=skip
PKG_BUILD_DIR:=$(BUILD_DIR)/$(PKG_NAME)-$(PKG_VERSION)

# ---------------------------------------------------------------------------
# Prebuilt WebUI assets -- TODO(release)
# ---------------------------------------------------------------------------
# web/dist is gitignored, but `-tags embedweb` needs web/dist at compile time
# (`//go:embed all:dist` in web/embed.go). Building the frontend inside the
# OpenWrt build would require a Node.js host toolchain that the SDK does not
# provide, so this draft follows the AdGuardHome pattern: fetch a prebuilt
# tarball and unpack it into the source tree in Build/Prepare.
#
# Required tarball layout: top-level `web/dist/...` so that unpacking into
# $(PKG_BUILD_DIR) yields $(PKG_BUILD_DIR)/web/dist. The tarball MUST be built
# from the same commit as PKG_SOURCE_VERSION. The CI `web-dist` artifact is
# ephemeral and is NOT a suitable package source; a future release step must
# publish a stable asset (no release workflow exists yet, by design).
# TODO(release): publish the tarball as a release asset and fill in:
#   WEB_DIST_URL  - release directory URL containing the asset (trailing slash)
#   WEB_DIST_HASH - sha256 of the tarball
WEB_DIST_VERSION:=$(PKG_VERSION)
WEB_DIST_FILE:=tunflow-web-dist-$(WEB_DIST_VERSION).tar.gz
WEB_DIST_URL:=https://github.com/sumce/tunflow/releases/download/v$(WEB_DIST_VERSION)/
WEB_DIST_HASH:=TODO_REPLACE_WITH_SHA256_OF_WEB_DIST_TARBALL

PKG_LICENSE:=MIT
PKG_LICENSE_FILES:=LICENSE
# TODO(release): use a real maintainer name and contact address before
# submitting the package to a feed.
PKG_MAINTAINER:=TunFlow contributors

# go.mod requires Go 1.27.5. OpenWrt 25.12's packages feed ships golang1.27 in
# addition to the default golang (1.26); requesting golang1.27/host explicitly
# selects a matching host toolchain. If the SDK's packages feed does not offer
# it, update/install the packages feed or adjust this line (see README.md).
PKG_BUILD_DEPENDS:=golang1.27/host
PKG_BUILD_PARALLEL:=1
PKG_BUILD_FLAGS:=no-mips16

# OpenWrt's Go package helpers live in the packages feed. The historical
# include/golang.mk no longer exists in current OpenWrt releases; the modern
# equivalent is lang/golang/golang-package.mk (which is what this package
# uses). The packages feed must be present in the SDK.
GO_PACKAGE_MK:=$(TOPDIR)/feeds/packages/lang/golang/golang-package.mk
ifeq ($(wildcard $(GO_PACKAGE_MK)),)
  $(error $(GO_PACKAGE_MK) not found; run "./scripts/feeds update packages && ./scripts/feeds install -a -p packages" in the SDK first)
endif

GO_PKG:=github.com/sumce/tunflow
GO_PKG_BUILD_PKG:=github.com/sumce/tunflow/cmd/tunflow
# Embed web/dist into the binary (see web/embed.go).
GO_PKG_TAGS:=embedweb
# cmd/tunflow/main.go declares the version variable `main.version`.
GO_PKG_LDFLAGS_X:=main.version=$(PKG_VERSION)

include $(INCLUDE_DIR)/package.mk
include $(GO_PACKAGE_MK)

define Package/tunflow
  SECTION:=net
  CATEGORY:=Network
  TITLE:=Multi-interface TUN proxy manager and network orchestrator
  URL:=https://github.com/sumce/tunflow
  DEPENDS:=$(GO_ARCH_DEPENDS) +ca-bundle +firewall4 +ip-full +kmod-tun
endef

define Package/tunflow/description
  TunFlow is a multi-virtual-interface proxy management and network
  orchestration platform for OpenWrt. It manages TUN devices, policy routing
  and nftables/firewall4 integration, and runs Mihomo as its data plane.
  The Mihomo core is downloaded, verified and updated by TunFlow itself; it is
  not provided by this package.
endef

define Package/tunflow/conffiles
/etc/config/tunflow
endef

define Download/tunflow-web-dist
  URL:=$(WEB_DIST_URL)
  URL_FILE:=$(WEB_DIST_FILE)
  FILE:=$(WEB_DIST_FILE)
  HASH:=$(WEB_DIST_HASH)
endef
$(eval $(call Download,tunflow-web-dist))

define Build/Prepare
	$(call Build/Prepare/Default)
	@[ -f $(DL_DIR)/$(WEB_DIST_FILE) ] || { \
		echo "ERROR: $(WEB_DIST_FILE) is missing. Fill WEB_DIST_URL/WEB_DIST_HASH and run 'make package/tunflow/download'."; \
		false; \
	}
	gzip -dc $(DL_DIR)/$(WEB_DIST_FILE) | $(HOST_TAR) -C $(PKG_BUILD_DIR) $(TAR_OPTIONS)
	@[ -f $(PKG_BUILD_DIR)/web/dist/index.html ] || { \
		echo "ERROR: $(WEB_DIST_FILE) did not unpack to web/dist/index.html; expected top-level web/dist/ in the tarball."; \
		false; \
	}
endef

define Package/tunflow/install
	$(INSTALL_DIR) $(1)/usr/bin
	$(INSTALL_BIN) $(GO_PKG_BUILD_BIN_DIR)/tunflow $(1)/usr/bin/tunflow

	$(INSTALL_DIR) $(1)/etc/init.d
	$(INSTALL_BIN) ./files/tunflow.init $(1)/etc/init.d/tunflow

	$(INSTALL_DIR) $(1)/etc/config
	$(INSTALL_CONF) ./files/tunflow.config $(1)/etc/config/tunflow
endef

$(eval $(call BuildPackage,tunflow))
