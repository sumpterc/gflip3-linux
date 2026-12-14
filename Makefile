# Go Flip 3 Linux - build entry points.  `make help`.
include RELEASE
B      := build
NAME   ?= gflip3-linux
ZIMG   ?= $(B)/zImage
DTBF   ?= $(B)/gflip3.dtb

.PHONY: help boot initramfs kernel go rootfs verify-release provision clean
help:
	@echo "make verify-release  check downloaded release files against RELEASE: IMG=... MODULES=..."
	@echo "make initramfs       build/ramdisk.img from initramfs/ (deterministic)"
	@echo "make boot            build/boot.img (signed) from ZIMG=$(ZIMG) DTBF=$(DTBF) + initramfs"
	@echo "make kernel          kernel/build.sh: zImage, DTB, modules archive (slow: 1 h on a Pi 5)"
	@echo "make go              cross-build the Go daemons into go/out/"
	@echo "make rootfs          hint: sudo tools/mkrootfs.sh (base Debian image; see docs/INSTALL.md)"
	@echo "make provision       apply rootfs/ overlay to a running phone (idempotent)"
	@echo "flash: tools/gf3 flash-boot build/boot.img [--reboot]"

$(B):
	mkdir -p $(B)
initramfs: | $(B)
	initramfs/build.sh $(B)/ramdisk.img
	@md5sum $(B)/ramdisk.img
boot: initramfs
	python3 -I boot/mkboot.py --kernel $(ZIMG) --dtb $(DTBF) --ramdisk $(B)/ramdisk.img \
	  --cmdline boot/cmdline --name $(NAME) -o $(B)/boot-unsigned.img
	boot/sign.sh $(B)/boot-unsigned.img $(B)/boot.img
	@md5sum $(B)/boot.img
kernel:
	kernel/build.sh
go:
	go/build.sh
verify-release:
	@test -n "$(IMG)" -a -n "$(MODULES)" || { echo "usage: make verify-release IMG=boot.img MODULES=modules.tar.zst"; exit 1; }
	@echo "$(BOOT_SHA256)  $(IMG)" | sha256sum -c
	@echo "$(MODULES_SHA256)  $(MODULES)" | sha256sum -c
	@boot/verify.sh $(IMG)
provision: go
	tools/provision.sh
rootfs:
	@echo "run: sudo tools/mkrootfs.sh   (needs make go and the modules archive; see docs/INSTALL.md)"
clean:   # keeps the fetched kernel tree and signer; remove build/ by hand for a full reset
	rm -rf $(B)/*.img $(B)/*.ext4 $(B)/zImage $(B)/gflip3.dtb $(B)/modules $(B)/*.tar.zst $(B)/kbuild go/out
