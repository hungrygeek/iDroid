// SPDX-License-Identifier: GPL-3.0-or-later

// The phone whose root ikernel was given. fwprep stamps the device tree's model in
// /System/Library/Caches/idroid/model; roots prepared before the stamp are the first
// phone. Identity and panel answers come from this table, not from the Android host:
// iOS lays itself out for its own panels and the app scales the picture to the host.
#pragma once
#include <cstddef>
#include <cstdint>

namespace idroid::model {

struct Panel {
  const char* pipe;  // the device-tree pipe the framebuffer shim sits on
  uint32_t index;    // the guest's display index
  uint32_t width;    // physical pixels the framebuffer service reports
  uint32_t height;
  uint32_t ppi;
  uint32_t canvas_width;  // pixels iOS renders, before a host-shaped override
  uint32_t canvas_height;
  uint32_t scale;
};

struct Canvas {
  uint32_t width;
  uint32_t height;
};

// One word of fwprep's shared-cache compositor patches, and the word it replaced.
struct CacheWord {
  uint64_t addr;
  uint32_t patched;
  uint32_t original;
};

struct Model {
  const char* device;
  const char* board;
  const char* target_type;
  const char* build;
  const char* kern_version;
  Panel panels[2];
  size_t panel_count;
  const CacheWord* compositor_words;
  size_t compositor_word_count;
  int32_t cpu_subtype;  // arm64e 2, arm64e_x1 12 (the cache header's)
  uint64_t display_metrics;  // SpringBoardServices' size table, where a canvas override goes
};

const Model* by_device(const char* device);
const Panel* panel_for(const Model& model, const char* pipe);

// A host-shaped rendering canvas for one pipe (--canvas dispsec=2154x2853). The
// physical panel and UI scale do not change: iOS itself lays out the wider or
// narrower point size, rather than the host stretching or cropping its picture.
// Returns false for an unknown pipe or a size that is not whole points.
bool override_canvas(const char* pipe, uint32_t width, uint32_t height);
bool canvas_overridden(const Panel& panel);
Canvas canvas(const Panel& panel);
// The panel as reported: a host-shaped canvas is a panel of that size, so the
// size iOS measures is the size its layout table was taught (kernel/loader.cpp).
Canvas physical(const Panel& panel);

// Reads the stamp under path::root(). Call once in the first process; forks keep it.
void load();
const Model& current();

}  // namespace idroid::model
