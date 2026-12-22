# fill.py <port> <scenario>: writes pages like the API's, at most as fast as Postgres could answer
import random,socket,sys,time
port,sc=int(sys.argv[1]),sys.argv[2]
s=socket.create_connection(("127.0.0.1",port)); f=s.makefile("rb"); R=random.Random(1)
def cmds(cs):
    b=b"".join(b"*%d\r\n"%len(c)+b"".join(b"$%d\r\n%s\r\n"%(len(x),x) for x in c) for c in cs); s.sendall(b)
    for _ in cs:
        l=f.readline()
        if not l: raise SystemExit("CONNECTION LOST")
        if l[:1]==b"-": print(l)
row=300
def size(t):
    if sc=="mixed": return 80+row*min(R.choice([0,1,3,8,15,21,21,21,21,51]),51), 300   # rows, searches/s
    p=int(t//25)%3                                                                    # switching: whole population changes size
    return [(80+21*row,300),(80,3000),(80+51*row,300)][p]
t0=time.time(); n=0; last=0
while (t:=time.time()-t0)<80:
    sz,rate=size(t); k=max(1,rate//20)
    cs=[(b"SET",b"search:page:v1:%064x"%R.getrandbits(256),b"x"*size(t)[0],b"EX",b"60") for _ in range(k)]
    cs+=[(b"SET",b"search:city:%d"%R.randrange(10),b"v"*26,b"EX",b"3600")]
    try: cmds(cs)
    except OSError as e: raise SystemExit(f"LOST at {t:.0f}s: {e}")
    n+=k; time.sleep(max(0,0.05-(time.time()-t0-t)))
print("sets",n)
