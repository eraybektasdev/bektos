# Panel güncelleme

`install/update.sh` yeni `paneld` ve `panel-agent` binary'lerini kurar, servisleri yeniden başlatır ve panel
20 saniye içinde `/api/v1/health` yanıtı vermezse **eski sürüme otomatik döner**.

```bash
sudo ./install/update.sh ./bin                      # derlenmiş binary'ler (SHA256SUMS varsa doğrulanır)
sudo ./install/update.sh https://…/bektos.tar.gz <sha256>   # indirme: beklenen SHA-256 zorunludur
```

Eski binary'ler ve veritabanı `/var/lib/bektos/update-backup/` altına yedeklenir.

## Sınırlar (dürüst durum)
- **Henüz yayınlanmış bir sürüm kanalı yok**: projenin imzalı release'leri ya da güncelleme sunucusu yok; paneldeki bir "Güncelle" düğmesi bu yüzden eklenmedi. Betik elinizdeki binary'yi (kendi derlemeniz ya da ileride yayınlanacak bir arşiv) güvenle kurar.
- İndirme modu yalnızca SHA-256 doğrular; **imza doğrulaması yok**. Özeti güvenilir bir kanaldan alın.
- Geri dönüş binary'leri geri koyar. Yeni sürüm veritabanı şemasını değiştirdiyse eski sürüm çalışmayabilir; bu durumda yedek `bektos.db` elle geri konur.
- Doğrulanan: test konteynerinde başarılı güncelleme ve bozuk binary ile otomatik geri dönüş. Gerçek VPS'te ve indirme modu (https + özet) denenmedi.
