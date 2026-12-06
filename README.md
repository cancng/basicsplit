# basicsplit

Windows için basit bir WireGuard split tunnel aracı. Sadece seçtiğin programların, sadece seçtiğin sitelere giden trafiğini VPN'den geçirir; geri kalan her şey normal bağlantından çıkar.

Örnek: sadece `chrome.exe` içinde ve sadece `wowhead.com` için VPN.

## İki çalışma modu

### Proxy modu (önerilen, `divert = false`)

WinDivert sürücüsü hiç yüklenmez. Program bir SOCKS5 proxy dinler ve kurallardaki alan adlarını içeren bir PAC dosyası üretip `http://127.0.0.1:<listen+1>/proxy.pac` adresinden servis eder, sonra Windows'un sistem proxy ayarına (`AutoConfigURL`) kaydeder. Tarayıcılar eşleşen alan adlarını bu proxy'ye yollar; proxy de bağlantıyı tünelden çıkarır. Program kapalıyken PAC yüklenemez ve tarayıcı her siteye doğrudan bağlanır. Program açıkken kurallı alan adları sadece tünelden çıkar; tünel cevap vermezse doğrudan bağlantıya düşmez.

- ✅ Çekirdek sürücüsü yok: Call of Duty gibi oyunların anti-cheat'i (Ricochet, 13.3 güncellemesinden itibaren) WinDivert sürücüsü sistemde yüklüyken oyunu sessizce kapatıyor. GoodbyeDPI kullanıcılarında da aynı sorun var. Proxy modunda bu sorunsuz birlikte çalışır.
- ✅ ECH (şifreli SNI) sorunu yok: tarayıcı alan adını proxy'ye zaten söyler.
- ✅ PAC HTTP üzerinden servis edilir (Chrome `file://` PAC URL'lerini yüklemez); WinINET'in ikili ayar cachetine de `InternetSetOption` ile doğru şekilde yazılır, çalışan tarayıcılar anında haberdar edilir.
- ⚠️ Kurallar alan adı bazlıdır; `exe` satırı yok sayılır. `domains` yazmayan kurallar devre dışı kalır.

### Divert modu (varsayılan, `divert = true`)

WinDivert, kural listesindeki exe'lerin giden TCP bağlantılarını programın içindeki yerel bir dinleyiciye yönlendirir. Dinleyici bağlantının ilk paketinden alan adını okur (TLS SNI veya HTTP Host). Alan adı listedeyse bağlantı tünelden, değilse doğrudan çıkar.

- ✅ Exe bazlı kurallar ve "exe'nin tüm TCP trafiği tünelden" kuralları çalışır.
- ⚠️ Çekirdek sürücüsü kullandığı için bazı anti-cheat'lerle aynı anda kullanılamaz.

## Nasıl çalışır

- Sunucu cevap vermeyi keserse tünel kendiliğinden yeni bir UDP portuna geçer. Bağlantı hataları ve bu geçişler `basicsplit.log` dosyasına yazılır.
- WireGuard tüneli program içinde kurulur (`wireguard-go` + netstack). Sanal ağ adaptörü oluşturulmaz, sistemin route tablosuna dokunulmaz.

## Kurulum

1. [Go](https://go.dev/dl/) kur ve derle:

   ```
   build.bat
   ```

2. VPN sağlayıcından aldığın WireGuard profilini (`.conf`) aynı klasöre koy.
3. `basicsplit.example.toml` dosyasını `basicsplit.toml` adıyla kopyala, `wireguard` satırına profilinin adını yaz ve kurallarını düzenle.
4. `divert = false` (proxy modu) istiyorsan config'te belirt; `listen` satırını da aç.
5. `basicsplit.exe`'yi çalıştır. Yönetici yetkisi ister (WireGuard tüneli için gerekli), sonra sistem tepsisine yerleşir.

Sadece divert modu için: [WinDivert 2.2.2](https://github.com/basil00/WinDivert/releases/tag/v2.2.2) paketini indir; `x64` klasöründeki `WinDivert.dll` ve `WinDivert64.sys` dosyalarını `basicsplit.exe`'nin yanına koy.

İlk çalıştırmada Windows Güvenlik Duvarı izin sorarsa izin ver; yakalanan bağlantılar programa gelen bağlantı olarak ulaşır.

## Kurallar

```toml
wireguard = "profil.conf"
divert = false          # proxy modu (önerilen); true veya hiç yazmazsan divert modu
listen = "127.0.0.1:1080" # proxy modunda zorunlu

[[rule]]
exe = "chrome.exe"        # proxy modunda yok sayılır
domains = ["wowhead.com", "zamimg.com"]

[[rule]]
exe = "baska.exe"   # domains yoksa exe'nin tüm TCP trafiği tünelden geçer (sadece divert modu)
```

- Bir alan adı alt alan adlarını da kapsar (`wowhead.com` → `www.wowhead.com`).
- Dosyayı kaydedince kurallar birkaç saniye içinde yeniden yüklenir. `wireguard` ve `listen` değişiklikleri için programı yeniden başlat.

## Tepsi menüsü

- **Aktif:** yakalamayı açar/kapatır. Kapalıyken açık bağlantılar kopmaz.
- **Windows ile başlat:** oturum açılışında UAC sormadan başlaması için Görev Zamanlayıcı'da bir görev oluşturur.
- **Kuralları düzenle / Logu göster:** `basicsplit.toml` ve `basicsplit.log` dosyalarını açar.

## Sınırlamalar

- Sadece TCP tünellenir. UDP kullanan programlar (çoğu oyun) desteklenmez.
- Kural listesindeki exe'lerin QUIC (UDP 443) trafiği düşürülür; tarayıcı TCP'ye geçer.
- Tarayıcı alan adını şifrelerse (ECH) site eşleşmez ve doğrudan çıkar. Chrome'da "Güvenli DNS kullan" ayarını kapatmak bunu önler.
- Bazı anti-cheat sistemleri WinDivert sürücüsünden hoşlanmaz; oyun oynarken programı kapatmak daha güvenlidir.

## Kullanılanlar

- [wireguard-go](https://git.zx2c4.com/wireguard-go/)
- [WinDivert](https://github.com/basil00/WinDivert)
- [fyne.io/systray](https://github.com/fyne-io/systray)
