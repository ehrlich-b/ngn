# NGN

NGN is a UCI chess engine written in Go by every LLM released since 2025, at
the request of Bryan Ehrlich, with its own NNUE trainer in PyTorch. It started
as an LLM benchmark and has become a serious attempt at a top-10 chess engine
and the top chess engine written in Go. It brings together the best published
techniques from the open-source engines we know of, implemented in NGN's own
code. The default network is embedded in the executable. This is the
development repository; it includes research tools and records.

Releases and downloads live in
[ngn-releases](https://github.com/ehrlich-b/ngn-releases).
Development commits may differ from the published releases.

**How we're doing (December 29, 2026):**

- **0.6.0 is out:** [download it here](https://github.com/ehrlich-b/ngn-releases/releases/tag/v0.6.0),
  for Windows, Linux, ARM Linux and Android.
- **0.6.0 is on CCRL 40/15:** 3587 ±110 from its first 12 games. That is
  provisional, and 24 Elo short of the single-CPU top 10, which starts at 3611.
- **0.6.0 is 10th of 21 on [Ipman Chess](https://ipmanchess.yolasite.com/r9-7945hx-ai-engines.php)'s**
  list of AI-assisted engines, after 9,000 games.
- **0.5.0 is ranked on both CCRL lists:** 3539 ±17 from 700 games on 40/15 and
  3641 ±15 from 1,060 games on Blitz, 65th among single-CPU engines on each.
- **Go:** NGN is first among engines written in Go on both CCRL lists, ahead of
  Rodent V 1.2.

## Strength

**CCRL 40/15.** NGN 0.6.0 (1 CPU) is listed at **3587 ±110** from its first 12
games on the list computed December 29, 2026
([engine page](https://computerchess.org.uk/4040/cgi/engine_details.cgi?print=Details&each_game=0&eng=NGN%200.6.0%2064-bit)).
All 12 were draws, against engines rated 3581 to 3638. That is provisional; CCRL
ranks an entry once it has 200 games. NGN 0.5.0 (1 CPU) is ranked
**#77 at 3539 ±17** from 700 games
([engine page](https://computerchess.org.uk/4040/cgi/engine_details.cgi?print=Details&each_game=0&eng=NGN%200.5.0%2064-bit)).
That counts each engine once, by its best version. Among single-CPU engines it
is 65th; the top 10 there starts at 3611. NGN 0.3.0 (1 CPU) is at 3430 ±28 from
235 games.

**CCRL Blitz.** NGN 0.5.0 (1 CPU) is ranked **#74 at 3641 ±15** from 1,060 games
on the list computed December 25, 2026
([engine page](https://computerchess.org.uk/404/cgi/engine_details.cgi?print=Details&each_game=0&eng=NGN%200.5.0%2064-bit)).
Among single-CPU engines it is 65th; the top 10 there starts at 3759. 0.6.0
isn't on this list yet.

**Ipman Chess.** NGN 0.6.0 is **10th of 21** on
[Ipman's list of AI-assisted engines](https://ipmanchess.yolasite.com/r9-7945hx-ai-engines.php)
(December 29, 2026), counting each engine once, by its best version. It scored
54.0% over 9,000 games at one second a move on a Ryzen 9 7945HX: 1,471 wins,
6,771 draws and 758 losses. Its rating there is 3562, and 0.5.0's is 3469. The
list has its own scale, so the numbers don't compare with CCRL's. Stockfish is
first on it, at 3647.

**Where that is.** On CCRL 40/15, 0.5.0's 3539 is level with 2020's state of the
art: on the same list Stockfish 11 (January 2020) is 3491 and Stockfish 12
(September 2020, the first Stockfish with an NNUE network) is 3542. 0.6.0's
early 3587 would be about 31st among single-CPU engines if it held. We're still
pushing.

**Go.** NGN is the highest-rated chess engine written in Go on both CCRL Blitz
and CCRL 40/15. On Blitz, NGN 0.5.0's 3641 ±15 is ahead of Rodent V 1.2 at
3544 ±13. On 40/15, its 3539 ±17 is ahead of Rodent V 1.2 at 3469 ±18. The error
ranges don't overlap on either list. None of the engines rated above NGN is written in Go, as
far as their published sources show.

**0.6.0 against engines near 10th place (our own testing).** 0.6.0 scored 48.7% over 300 games against Crownd 1.0, Hobbes 4.0, Integral v8, pawnocchio 2.0.1 and Viridithas 20.0.0: 2 wins, 288 draws and 10 losses, or -9 Elo [-18, -2]. Those five are 8th to 13th on CCRL's 40/15 single-CPU list, at 3608 to 3611. The games were one thread at 40 moves in 450 seconds on a Ryzen 7 9800X3D, about CCRL's 40/15 pace, with 3-5-piece tablebases except against Hobbes. This is not a CCRL rating.

**0.6.0 against 0.5.0 (our own testing, 60+0.5, one thread):** +66.8 Elo
[+54, +80] over 400 games, without tablebases. The release build searches about 1.5 times as
many positions a second as the build that played that match (about 1.4 times on
processors without AVX-512), and picks the same moves in a 100-position check.

**0.5.0 against 0.4.0 (our own testing, 10+0.1, one thread):** +183 Elo [+170, +197] over 1,000 games.

**0.4.0 against earlier NGN (our own testing, 10+0.1, one thread):** +222
[+196, +248] Elo against 0.3.0 over 1,000 games, and +104 [+68, +140] against
the October 19 development build over 385 games. Before CCRL tested it, our
estimate for 0.4.0 on 40/15 was roughly 3450-3550.

**Earlier Blitz estimate, October 19 development build: about 3580 CCRL Blitz
(8 threads).** This is our own measurement, not an official rating. A 320-game
gauntlet at 10+0.1 with 8 threads against Koivisto 6.0, akimbo 1.0.0, Black
Marlin 9.0 and Berserk 12, using their CCRL Blitz 8CPU ratings as fixed anchors,
measured **3582 [3542, 3623]**. A longer 120+1 run against three of those
anchors stopped early at 368 games, at 3629 [3593, 3665].

For scale: CCRL 40/15 ratings run lower than Blitz ratings (Stockfish 19 is
3649 on 40/15 and 3805 on Blitz). The same kind of local calibration put 0.3.0
at 3462 against CCRL Blitz 1CPU anchors, and CCRL 40/15 now rates it 3430.

Measurement methods and the match ledger are described in
[docs/STRENGTH.md](docs/STRENGTH.md). The dated protocols, opponent anchors,
results and limitations are kept in [experiments/](experiments/).

## Build, test and run

Use Go 1.21.2 or newer. These builds target AMD64 CPUs with AVX2 support;
use `GOAMD64=v1` for a portable AMD64 build. Keep `default.pgo` in the root.

```sh
GOAMD64=v3 go build -tags=ngn_candidate -trimpath -ldflags "-X main.releaseVersion=0.6.0" -o ngn .
GOOS=windows GOARCH=amd64 GOAMD64=v3 go build -tags=ngn_candidate -trimpath -ldflags "-X main.releaseVersion=0.6.0" -o ngn.exe .
go vet ./...
go test -short ./...
./ngn
```

Use a UCI-compatible chess GUI, or type these commands into the engine:

```text
uci
isready
position startpos
go depth 8
quit
```

`Hash` sets hash memory in MB; `Threads` sets the search thread count.
Pondering is not supported. Use `UseNNUE=false` for classical evaluation.
For reproducible binary comparisons across commits, build clean source archives
with the same Go toolchain, environment and `default.pgo`; Git checkouts embed
revision metadata by default.

## Repository map

- `engine/`: board, move generation, evaluation, search and UCI handling.
- `internal/`: shared tools for match records, measurement and other support.
- `cmd/`: analysis, data generation, training conversion and match commands.
- `trainer/`: NGN's NNUE training and export tools.
- `web/`: browser chess interface.
- `experiments/`: dated protocols, results and preserved evidence.
- `docs/`: architecture, measurement, provenance and historical notes.
- `testdata/` and `scripts/`: fixtures and development helpers.

## License and credits

NGN is GPL-3.0-only; see [LICENSE](LICENSE) and
[LICENSE-GRANT.txt](LICENSE-GRANT.txt). Credits and historical origins are
recorded in [NOTICE](NOTICE) and [docs/THIRD_PARTY.md](docs/THIRD_PARTY.md).
Credits for 0.6.0 are in the
[release's NOTICE](https://github.com/ehrlich-b/ngn-releases/blob/main/NOTICE).
Training-data terms are recorded in [LICENSES/](LICENSES/).
NGN is developed with AI assistance.
