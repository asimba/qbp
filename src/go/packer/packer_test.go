package packer

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"testing"
)

// ---------------------------------------------------------------------------
// Вспомогательные типы
// ---------------------------------------------------------------------------

// readWriter объединяет Reader (для чтения) и Writer (для записи),
// чтобы удовлетворять интерфейсу iotype пакета packer.
// Для входного потока Writer — это io.Discard (или отдельный буфер),
// для выходного — bytes.Buffer.
type readWriter struct {
	r *bytes.Reader
	w *bytes.Buffer
}

func newReader(r *bytes.Reader) *readWriter {
	return &readWriter{r: r, w: &bytes.Buffer{}}
}

func (rw *readWriter) Read(p []byte) (int, error)  { return rw.r.Read(p) }
func (rw *readWriter) Write(p []byte) (int, error) { return rw.w.Write(p) }

// roundTrip прогоняет data через компрессор и декомпрессор в заданном режиме
// и возвращает восстановленные данные.
func roundTrip(t *testing.T, mode int, data []byte) []byte {
	t.Helper()

	// --- сжатие ---
	var compressed bytes.Buffer
	comp, err := NewCompressor(newReader(bytes.NewReader(data)), &compressed, nil, mode)
	if err != nil {
		t.Fatalf("NewCompressor(mode=%d): %v", mode, err)
	}
	if err := comp.Proceed(); err != nil {
		t.Fatalf("compress Proceed(mode=%d): %v", mode, err)
	}

	// --- распаковка ---
	var restored bytes.Buffer
	decomp, err := NewDecompressor(newReader(bytes.NewReader(compressed.Bytes())), &restored, nil, mode)
	if err != nil {
		t.Fatalf("NewDecompressor(mode=%d): %v", mode, err)
	}
	if err := decomp.Proceed(); err != nil {
		t.Fatalf("decompress Proceed(mode=%d): %v", mode, err)
	}

	return restored.Bytes()
}

// ---------------------------------------------------------------------------
// Генераторы тестовых данных
// ---------------------------------------------------------------------------

func genEmpty() []byte { return nil }

func genSingleByte() []byte { return []byte{0x42} }

func genSmallText() []byte {
	return []byte("Hello, World! Hello, World! Hello, World!")
}

func genRepeating() []byte {
	b := make([]byte, 100_000)
	for i := range b {
		b[i] = 0xAA
	}
	return b
}

func genPeriodic() []byte {
	pattern := []byte("abcdefgh")
	b := make([]byte, 64*1024)
	for i := range b {
		b[i] = pattern[i%len(pattern)]
	}
	return b
}

func genRandom(n int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	b := make([]byte, n)
	r.Read(b)
	return b
}

func genAllBytes() []byte {
	b := make([]byte, 256)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

func genMixed() []byte {
	var b bytes.Buffer
	b.Write(genRandom(1000, 1))
	b.Write(genRepeating()[:5000])
	b.Write(genSmallText())
	b.Write(genRandom(2000, 2))
	b.Write(genPeriodic()[:10000])
	return b.Bytes()
}

// ---------------------------------------------------------------------------
// Табличные round-trip тесты
// ---------------------------------------------------------------------------

func TestRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"empty", genEmpty()},
		{"single_byte", genSingleByte()},
		{"small_text", genSmallText()},
		{"all_bytes", genAllBytes()},
		{"repeating", genRepeating()},
		{"periodic", genPeriodic()},
		{"random_1k", genRandom(1024, 42)},
		{"random_64k", genRandom(64*1024, 43)},
		{"mixed", genMixed()},
		{"size_65535", genRandom(65535, 44)},
		{"size_65536", genRandom(65536, 45)},
		{"size_65537", genRandom(65537, 46)},
		{"size_258", genRandom(258, 47)},
		{"size_259", genRandom(259, 48)},
		{"size_260", genRandom(260, 49)},
		{"size_131071", genRandom(131071, 50)},
		{"size_131072", genRandom(131072, 51)},
		{"size_131073", genRandom(131073, 52)},
		{"size_262144", genRandom(262144, 53)},
	}

	modes := []struct {
		name string
		mode int
	}{
		{"RC32", RC32},
		{"LZ16", LZ16},
	}

	for _, m := range modes {
		for _, c := range cases {
			t.Run(fmt.Sprintf("%s/%s", m.name, c.name), func(t *testing.T) {
				got := roundTrip(t, m.mode, c.data)
				if !bytes.Equal(got, c.data) {
					t.Fatalf("round-trip mismatch (mode=%s, case=%s): got %d bytes, want %d bytes",
						m.name, c.name, len(got), len(c.data))
				}
			})
		}
	}
}

// ---------------------------------------------------------------------------
// Проверка, что сжатие реально что-то сжимает на избыточных данных
// ---------------------------------------------------------------------------

func TestCompressionRatio(t *testing.T) {
	data := genPeriodic()

	for _, mode := range []int{RC32, LZ16} {
		var compressed bytes.Buffer
		comp, err := NewCompressor(newReader(bytes.NewReader(data)), &compressed, nil, mode)
		if err != nil {
			t.Fatal(err)
		}
		if err := comp.Proceed(); err != nil {
			t.Fatal(err)
		}
		if compressed.Len() >= len(data) {
			t.Errorf("mode=%d: compressed size %d >= original %d (данные должны сжиматься)",
				mode, compressed.Len(), len(data))
		}
	}
}

func TestCompressionRatios(t *testing.T) {
	datasets := map[string][]byte{
		"Empty":    nil,
		"Small":    genSmallText(),
		"Periodic": genPeriodic(),
		"Random":   genRandom(64*1024, 99),
		"Mixed":    genMixed(),
	}
	for name, data := range datasets {
		for _, mode := range []int{RC32, LZ16} {
			var compressed bytes.Buffer
			comp, _ := NewCompressor(newReader(bytes.NewReader(data)), &compressed, nil, mode)
			comp.Proceed()
			ratio := 0.0
			if len(data) > 0 {
				ratio = float64(compressed.Len()) / float64(len(data))
			}
			t.Logf("%-10s mode=%d: %6d -> %6d (ratio %.3f)",
				name, mode, len(data), compressed.Len(), ratio)
		}
	}
}

// ---------------------------------------------------------------------------
// Проверка кодов ошибок
// ---------------------------------------------------------------------------

func TestNewCompressorWrongMode(t *testing.T) {
	var buf bytes.Buffer
	_, err := NewCompressor(newReader(bytes.NewReader(nil)), &buf, nil, 999)
	if err == nil {
		t.Fatal("ожидалась ошибка для неверного режима")
	}
	var pe PackError
	if !errors.As(err, &pe) || pe != ErrWrongMode {
		t.Fatalf("ожидался ErrWrongMode, получено %v", err)
	}
}

func TestNewDecompressorWrongMode(t *testing.T) {
	var buf bytes.Buffer
	_, err := NewDecompressor(newReader(bytes.NewReader(nil)), &buf, nil, -1)
	if err == nil {
		t.Fatal("ожидалась ошибка для неверного режима")
	}
	var pe PackError
	if !errors.As(err, &pe) || pe != ErrWrongMode {
		t.Fatalf("ожидался ErrWrongMode, получено %v", err)
	}
}

// ---------------------------------------------------------------------------
// Декомпрессия повреждённых данных должна возвращать ошибку, а не паниковать
// ---------------------------------------------------------------------------

func TestDecompressCorrupt(t *testing.T) {
	data := genMixed()
	var compressed bytes.Buffer
	comp, err := NewCompressor(newReader(bytes.NewReader(data)), &compressed, nil, RC32)
	if err != nil {
		t.Fatal(err)
	}
	if err := comp.Proceed(); err != nil {
		t.Fatal(err)
	}

	raw := compressed.Bytes()
	if len(raw) < 8 {
		t.Skip("слишком короткий поток для порчи")
	}
	raw[len(raw)/2] ^= 0xFF

	var out bytes.Buffer
	decomp, err := NewDecompressor(newReader(bytes.NewReader(raw)), &out, nil, RC32)
	if err != nil {
		return
	}
	_ = decomp.Proceed()
}

// ---------------------------------------------------------------------------
// Проверка канала прогресса
// ---------------------------------------------------------------------------

func TestProgressChannel(t *testing.T) {
	data := genPeriodic()
	stat := make(chan Progress, 64)

	go func() {
		for range stat {
		}
	}()

	var compressed bytes.Buffer
	comp, err := NewCompressor(newReader(bytes.NewReader(data)), &compressed, stat, LZ16)
	if err != nil {
		close(stat)
		t.Fatal(err)
	}
	err = comp.Proceed()
	close(stat)
	if err != nil {
		t.Fatal(err)
	}
	if compressed.Len() == 0 {
		t.Fatal("пустой сжатый поток")
	}
}

// ---------------------------------------------------------------------------
// Бенчмарки
// ---------------------------------------------------------------------------

func BenchmarkCompress(b *testing.B) {
	datasets := map[string][]byte{
		"Periodic": genPeriodic(),
		"Random":   genRandom(64*1024, 99),
		"Mixed":    genMixed(),
	}
	modes := map[string]int{"RC32": RC32, "LZ16": LZ16}
	for dn, data := range datasets {
		for mn, mode := range modes {
			b.Run(dn+"/"+mn, func(b *testing.B) {
				b.SetBytes(int64(len(data)))
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					var compressed bytes.Buffer
					comp, err := NewCompressor(newReader(bytes.NewReader(data)), &compressed, nil, mode)
					if err != nil {
						b.Fatal(err)
					}
					if err := comp.Proceed(); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkDecompress(b *testing.B) {
	datasets := map[string][]byte{
		"Periodic": genPeriodic(),
		"Random":   genRandom(64*1024, 99),
		"Mixed":    genMixed(),
	}
	modes := map[string]int{"RC32": RC32, "LZ16": LZ16}
	for dn, data := range datasets {
		for mn, mode := range modes {
			// Сжимаем один раз вне цикла b.N.
			var compressed bytes.Buffer
			comp, err := NewCompressor(newReader(bytes.NewReader(data)), &compressed, nil, mode)
			if err != nil {
				b.Fatal(err)
			}
			if err := comp.Proceed(); err != nil {
				b.Fatal(err)
			}
			raw := compressed.Bytes()

			b.Run(dn+"/"+mn, func(b *testing.B) {
				b.SetBytes(int64(len(data)))
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					var restored bytes.Buffer
					decomp, err := NewDecompressor(newReader(bytes.NewReader(raw)), &restored, nil, mode)
					if err != nil {
						b.Fatal(err)
					}
					if err := decomp.Proceed(); err != nil {
						b.Fatal(err)
					}
					if restored.Len() != len(data) {
						b.Fatalf("decompressed %d bytes, want %d", restored.Len(), len(data))
					}
				}
			})
		}
	}
}

// ---------------------------------------------------------------------------
// Fuzz-тест
// ---------------------------------------------------------------------------

func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0})
	f.Add([]byte("hello"))
	f.Add(bytes.Repeat([]byte{0xAA}, 300))
	f.Add(genAllBytes())

	f.Fuzz(func(t *testing.T, data []byte) {
		for _, mode := range []int{RC32, LZ16} {
			got := roundTrip(t, mode, data)
			if !bytes.Equal(got, data) {
				t.Fatalf("mode=%d: round-trip mismatch on %d bytes", mode, len(data))
			}
		}
	})
}
