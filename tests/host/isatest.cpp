// SPDX-License-Identifier: GPL-3.0-or-later

// arm64e_x1 in software (kernel/isa_compat.cpp): encodings from the assembler
// (clang -march=armv9.5-a+pauth-lr+cpa+cssc), results by hand.
#include <cstdint>
#include <cstdio>
#include <ucontext.h>

#include "../../kernel/isa_compat.h"

namespace {
int failures;
uint32_t g_word;

ucontext_t run(uint32_t word, uint64_t x1 = 0, uint64_t x2 = 0, uint64_t x3 = 0) {
  g_word = word;
  ucontext_t uc{};
  uc.uc_mcontext.pc = reinterpret_cast<uint64_t>(&g_word);
  uc.uc_mcontext.sp = 0x100001000;
  uc.uc_mcontext.regs[1] = x1;
  uc.uc_mcontext.regs[2] = x2;
  uc.uc_mcontext.regs[3] = x3;
  uc.uc_mcontext.regs[30] = 0x100002000;
  if (!idroid::isa_compat::emulate(&uc)) {
    printf("not emulated: %#08x\n", word);
    ++failures;
  }
  return uc;
}
void expect(const char* what, uint64_t got, uint64_t want) {
  if (got != want) {
    printf("%s: %#llx, want %#llx\n", what, (unsigned long long)got, (unsigned long long)want);
    ++failures;
  }
}
}  // namespace

int main() {
  expect("pacibsppc pc", run(0xDAC1A7FE).uc_mcontext.pc, reinterpret_cast<uint64_t>(&g_word) + 4);
  expect("autibsppc pc", run(0xF3A0007F).uc_mcontext.pc, reinterpret_cast<uint64_t>(&g_word) + 4);
  expect("retabsppc", run(0x5520009F).uc_mcontext.pc, 0x100002000);
  expect("addpt x0,x1,x2,lsl3", run(0x9A022C20, 100, 5).uc_mcontext.regs[0], 140);
  expect("subpt x0,x1,x2,lsl3", run(0xDA022C20, 100, 5).uc_mcontext.regs[0], 60);
  expect("addpt sp,sp,x2,lsl7", run(0x9A023FFF, 0, 2).uc_mcontext.sp, 0x100001000 + 256);
  expect("maddpt", run(0x9B620C20, 6, 7, 100).uc_mcontext.regs[0], 142);
  expect("msubpt", run(0x9B628C20, 6, 7, 100).uc_mcontext.regs[0], 58);
  expect("smax x", run(0x9AC26020, -5ull, 3).uc_mcontext.regs[0], 3);
  expect("smin x", run(0x9AC26820, -5ull, 3).uc_mcontext.regs[0], -5ull);
  expect("umax x", run(0x9AC26420, -5ull, 3).uc_mcontext.regs[0], -5ull);
  expect("umin x", run(0x9AC26C20, -5ull, 3).uc_mcontext.regs[0], 3);
  expect("smax w", run(0x1AC26020, 0xFFFFFFFB, 3).uc_mcontext.regs[0], 3);
  expect("smax x,#5", run(0x91C01420, 3).uc_mcontext.regs[0], 5);
  expect("smax x,#-1", run(0x91C3FC20, -5ull).uc_mcontext.regs[0], -1ull);
  expect("umax x,#255", run(0x91C7FC20, 3).uc_mcontext.regs[0], 255);
  expect("smin x,#5", run(0x91C81420, 3).uc_mcontext.regs[0], 3);
  expect("umin x,#5", run(0x91CC1420, 9).uc_mcontext.regs[0], 5);
  expect("abs x", run(0xDAC02020, -7ull).uc_mcontext.regs[0], 7);
  expect("abs w", run(0x5AC02020, 0xFFFFFFF9).uc_mcontext.regs[0], 7);
  expect("cnt x", run(0xDAC01C20, 0xF0F0).uc_mcontext.regs[0], 8);
  expect("ctz x", run(0xDAC01820, 0x1000).uc_mcontext.regs[0], 12);
  expect("ctz w,0", run(0x5AC01820, 0).uc_mcontext.regs[0], 32);
  if (failures) return 1;
  printf("isatest: ok\n");
}
