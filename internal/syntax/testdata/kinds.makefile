VERSION ?= 1.2.3
CC := gcc
CFLAGS := -Wall -O2

.PHONY: all test clean
all: build/app

build/app: main.c util.c
	@mkdir -p build
	$(CC) $(CFLAGS) -o $@ $^

test: build/app
	./build/app --test

ifeq ($(OS),Windows_NT)
BIN := app.exe
else
BIN := app
endif

include extra.mk
export VERSION
