# Postfix takma ad veritabani (boky/postfix acilisinda /docker-init.d altindaki betikler calistirilir).
#
# NEDEN: imajda alias_maps = lmdb:/etc/aliases ama yalniz eski /etc/aliases.db dosyasi var; /etc/aliases.lmdb
# olmadigi icin smtpd her baslayisinda "error: open database /etc/aliases.lmdb: No such file or directory"
# yaziyordu. Konteynerde elle `newaliases` calistirmak sorunu giderir ama
# konteyner yeniden yaratilinca geri gelir; bu betik her acilista dosyayi yeniden uretir.
#
# Bilerek calistirilabilir DEGIL (imaj boyle dosyalari ayri bir bash ile calistirir, acilis kabuguna
# karismaz) ve her kosulda 0 ile biter: takma ad dosyasi uretilemezse posta yine de baslar.
newaliases 2>/dev/null || postalias /etc/aliases 2>/dev/null || true
