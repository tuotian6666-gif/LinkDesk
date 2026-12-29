"""Render the application icon and the two display illustrations."""
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont, ImageFilter
import math
base=Path(__file__).resolve().parent
win=base.parent/'win'
def arrow(d,x,y,k,color):
    d.polygon([(x+round(k*i),y+round(k*j)) for i,j in [(0,0),(104,42),(63,56),(48,101)]],color)
def make_icon():
    img=Image.new('RGBA',(1024,1024))
    d=ImageDraw.Draw(img)
    d.rounded_rectangle((48,48,976,976),radius=218,fill='#102634')
    d.rounded_rectangle((100,100,924,924),radius=176,outline='#224251',width=8)
    arrow(d,205,212,4.45,'#56E2C4')
    arrow(d,819,812,-4.45,'#ffffff')
    img.save(base/'linkdesk.ico',sizes=[(i,i) for i in (16,24,32,48,64,128,256)])
    img.save(base/'linkdesk.icns')
make_icon()

S=4
def scale(a):return tuple(round(S*i) for i in a)
def panel(left,active):
    W,H=480,152
    img=Image.new('RGB',(S*W,S*H),'white')
    d=ImageDraw.Draw(img)
    def box(bb,r,c,edge=None,weight=1):
        d.rounded_rectangle(scale(bb),radius=round(S*r),fill=c,outline=edge,width=round(S*weight))
    def line(bb,c,w=1):d.line(scale(bb),fill=c,width=round(S*w))
    def label(x,y,s,sz,c,bold=False):
        f=ImageFont.truetype('C:/Windows/Fonts/'+('seguisb.ttf' if bold else 'segoeui.ttf'),S*sz)
        d.text(scale((x,y)),s,font=f,fill=c,anchor='mm')
    box((0,0,W-.25,H-.25),15,'#102634')
    for x in range(15,W-10,15):
        for y in range(15,H-5,15):
            d.ellipse(scale((x-.65,y-.65,x+.65,y+.65)),fill='#274451')
    for x in (216,229,242,255):
        line((x,66,x+6,66),'#5F858C',1.6)
    def mon(cx,mac):
        on=mac==active
        outline='#79E8D4' if on else '#A0B8C5'
        screen='#1A574F' if on else '#263E4F'
        c1,c2=('#277A70','#1B6863') if on else ('#35546B','#304B60')
        w=60 if mac else 65
        y=32 if mac else 23
        bottom=102 if mac else 94
        if not mac:
            box((cx-10,bottom-1,cx+10,105),2,outline)
            box((cx-26,104,cx+26,107),1.5,outline)
        box((cx-w,y,cx+w,bottom),6,'#0C1B29',outline,1.75)
        box((cx-w+4,y+4,cx+w-4,bottom-4),3,screen)
        for j,col in enumerate([c2,c1]):
            xx=range(-w+5,w-4)
            coords=[(cx+i,bottom-28+10*j+11*math.sin((i/34)+j*1.9)) for i in xx]
            d.polygon([scale(k) for k in coords+[(cx+w-5,bottom-5),(cx-w+5,bottom-5)]],fill=col)
        if mac:
            box((cx-9,y+2,cx+9,y+7),2,'#0C1B29')
            box((cx-70,101,cx+70,106),2.5,outline)
            box((cx-10,101,cx+10,103),1,'#546976')
        if on:
            arrow(d,*scale((cx-8,(y+bottom)/2-9)),0.204*S,'#ffffff')
        label(cx,126,'MacBook' if mac else 'Windows',13,'#80F4D9' if on else '#D3E1ED',True)
    mon(132,left)
    mon(348,not left)
    for i in (-1,1):
        x=240+38*i
        line((x-i*5,61,x,66,x-i*5,71),'#83DCCA',1.6)
    img.resize((W*3,H*3),Image.Resampling.LANCZOS).save(win/f'screens{int(left)}{int(active)}.png',optimize=True)
for left in (False,True):
    for active in (False,True):panel(left,active)
