// Gecikmiş yanıt koruması: bir istek başlatıldığı andaki kimlik (site id) ile yanıt geldiği andaki kimlik
// aynı değilse sonuç yok sayılır. Bileşen yeniden bağlanmadan kimlik değişirse (#/site/5 -> #/site/6)
// önceki sitenin geç gelen yanıtı yeni sitenin durumunu ezmez. getId her çağrıda güncel kimliği döndürmeli (ref.current).
export function freshFor(getId, id, fn) {
  return (...args) => (getId() === id ? fn(...args) : undefined);
}
