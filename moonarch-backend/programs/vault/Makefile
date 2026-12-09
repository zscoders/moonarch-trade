# SBF_SDK is Agave's platform-tools-sdk/sbf/c directory.
# PLATFORM_TOOLS is the extracted Anza platform-tools release.
OUT ?= build
all: $(OUT)/moonarch_vault.so

$(OUT)/moonarch_vault.so: vault.c addresses.h
	mkdir -p $(OUT)
	$(PLATFORM_TOOLS)/llvm/bin/clang -target sbf -mcpu=v1 -fPIC -O2 -Werror -std=c17 -fno-builtin -isystem $(SBF_SDK)/inc -c vault.c -o $(OUT)/vault.o
	$(PLATFORM_TOOLS)/llvm/bin/ld.lld -z notext --shared --Bdynamic -T $(SBF_SDK)/sbf.ld --entry entrypoint -o $@ $(OUT)/vault.o

$(OUT)/test_router.so: tests/router.c
	mkdir -p $(OUT)
	$(PLATFORM_TOOLS)/llvm/bin/clang -target sbf -mcpu=v1 -fPIC -O2 -Werror -std=c17 -fno-builtin -isystem $(SBF_SDK)/inc -c $< -o $(OUT)/test_router.o
	$(PLATFORM_TOOLS)/llvm/bin/ld.lld -z notext --shared --Bdynamic -T $(SBF_SDK)/sbf.ld --entry entrypoint -o $@ $(OUT)/test_router.o

PYTHON ?= python3
test: $(OUT)/moonarch_vault.so $(OUT)/test_router.so
	$(PYTHON) tests/bank.py $(OUT)
