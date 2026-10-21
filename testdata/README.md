# Test fixtures

- `input_pcm16.wav` is a four-sample mono PCM16 fixture generated for this project.
- `input_cbr.mp3` is `mpeg2.mp3` from `github.com/hajimehoshi/go-mp3` v0.3.4's `example/` directory. The upstream fixture notes that its synthesized *Alice's Adventures in Wonderland* speech is based on the 1865 public-domain text by Lewis Carroll.
- `input_id3.mp3` is the same public-domain fixture with an empty ID3v2.3 tag prepended for tag-probing tests.
- `input_vbr.mp3` is derived from `input_cbr.mp3`; two late frame bitrate indexes and their frame padding/backpointer values are adjusted to exercise variable frame-size decoding. The audio content remains the public-domain speech fixture; this is a structural VBR test fixture, not a naturally encoded recording.
- `input_stereo.mp3` is a 16-frame excerpt from `classic.mp3` in `github.com/hajimehoshi/go-mp3` v0.3.4's `example/` directory, licensed under EFF OAL. Source: http://freemusicarchive.org/music/Advent_Chamber_Orchestra/Selections_from_the_2005-2006_Season/Advent_Chamber_Orchestra_-_04_-_Mozart_-_A_Little_Night_Music_allegro
