package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// FetchFunc url'yi dst dosyasına indirir ve yazılan baytların sha256'sını (küçük harf hex) döndürür. İndirici özeti
// yalnızca HESAPLAR; beklenen özetle karşılaştırma çağıranın işidir (böylece testte sahte indirici gerçek karşılaştırmayı
// sınar). Tüm katalog indirmeleri bu işlevden geçer: serbest bir adres hiçbir yerden ona ulaşamaz.
type FetchFunc func(ctx context.Context, url, dst string, maxBytes int64) (string, error)

// Testlerde değiştirilir.
var (
	catalogFetch   FetchFunc = defaultFetch
	catalogTmpRoot           = "/var/lib/bektos/catalog" // yalnızca root; indirilen arşivler burada geçici durur
)

func defaultFetch(ctx context.Context, url, dst string, maxBytes int64) (string, error) {
	return fetchWith(ctx, &http.Client{CheckRedirect: httpsRedirects}, url, dst, maxBytes)
}

// httpsRedirects: en çok 5 yönlendirme ve her biri https olmalı (özet zaten içeriği doğrular; bu, düz http'ye
// düşmeyi baştan keser).
func httpsRedirects(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("çok fazla yönlendirme")
	}
	if req.URL.Scheme != "https" {
		return errors.New("yönlendirme https değil")
	}
	return nil
}

func fetchWith(ctx context.Context, c *http.Client, url, dst string, maxBytes int64) (sum string, err error) {
	if !strings.HasPrefix(url, "https://") {
		return "", errors.New("yalnızca https adresinden indirilir")
	}
	if maxBytes <= 0 {
		return "", errors.New("indirme sınırı yok")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "bektOS-panel-agent")
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("indirilemedi: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("indirilemedi: sunucu %d döndü", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return "", fmt.Errorf("arşiv beklenenden büyük (%d MB, en çok %d MB)", resp.ContentLength>>20, maxBytes>>20)
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(dst)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", fmt.Errorf("indirme yarıda kesildi: %w", err)
	}
	if n > maxBytes {
		return "", fmt.Errorf("arşiv beklenenden büyük (en çok %d MB)", maxBytes>>20)
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return "", errors.New("indirme eksik kaldı")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

const catalogFetchTimeout = 20 * time.Minute

// catalogInstallLimit: bir katalog kurulumunun toplam süresi (bağlantı süresi de bu kadardır; istemci aynı değeri bekler).
const catalogInstallLimit = 45 * time.Minute
