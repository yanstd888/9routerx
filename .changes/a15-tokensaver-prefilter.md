---
bump: patch
---
perf(tokensaver): gate injection and tool-output compression on literal prefilter

DetectInjection and CompressMessagesWithConfig now skip the JSON decode and
the regexp/filter walk when the raw body contains no literal any pattern or
compressible shape needs. A body carrying a backslash always takes the walk,
because JSON \uXXXX escapes decode to bytes the raw body does not contain.
The gates are over-approximations: they never skip a body the walk would act
on, pinned by TestInjectionGateMatchesEveryPattern and
TestRTKGateMatchesEveryCompressibleShape.
